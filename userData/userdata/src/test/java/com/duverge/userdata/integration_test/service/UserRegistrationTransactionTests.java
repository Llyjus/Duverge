package com.duverge.userdata.integration_test.service;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertNotNull;
import static org.junit.jupiter.api.Assertions.assertNotEquals;
import static org.junit.jupiter.api.Assertions.assertNull;
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.junit.jupiter.api.Assertions.assertTrue;

import java.sql.Timestamp;
import java.time.Duration;
import java.time.LocalDateTime;
import java.util.concurrent.CyclicBarrier;
import java.util.concurrent.CountDownLatch;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import java.util.concurrent.Future;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.atomic.AtomicBoolean;

import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.boot.data.jpa.test.autoconfigure.DataJpaTest;
import org.springframework.boot.test.context.TestConfiguration;
import org.springframework.context.annotation.Bean;
import org.springframework.context.annotation.Import;
import org.springframework.dao.DataIntegrityViolationException;
import org.springframework.jdbc.core.JdbcTemplate;
import org.springframework.security.crypto.bcrypt.BCryptPasswordEncoder;
import org.springframework.transaction.annotation.Propagation;
import org.springframework.transaction.annotation.Transactional;

import com.duverge.userdata.entity.Message;
import com.duverge.userdata.entity.User;
import com.duverge.userdata.error.DuplicateMessageIdException;
import com.duverge.userdata.error.MessageIdProcessingException;
import com.duverge.userdata.internal.infra.LimitedDatabaseExecutor;
import com.duverge.userdata.internal.infra.redis.RedisService;
import com.duverge.userdata.repository.MessageRepository;
import com.duverge.userdata.repository.UserRepository;
import com.duverge.userdata.service.IdempotencyService;
import com.duverge.userdata.service.MessageService;
import com.duverge.userdata.service.UserService;

import io.micrometer.core.instrument.MeterRegistry;
import io.micrometer.core.instrument.simple.SimpleMeterRegistry;

@DataJpaTest(properties = {
        "spring.jpa.hibernate.ddl-auto=create-drop",
        "spring.jpa.show-sql=false"
})
@Import({ UserService.class, MessageService.class, IdempotencyService.class,
        UserRegistrationTransactionTests.TestBeans.class })
@Transactional(propagation = Propagation.NOT_SUPPORTED)
class UserRegistrationTransactionTests {

    @Autowired
    private UserRepository userRepository;
    @Autowired
    private MessageRepository messageRepository;
    @Autowired
    private JdbcTemplate jdbcTemplate;
    @Autowired
    private UserService userService;
    @Autowired
    private MessageService messageService;
    @Autowired
    private TestPasswordEncoder testPasswordEncoder;
    @Autowired
    private TestRedisService redisService;

    @BeforeEach
    void clearDatabase() {
        messageRepository.deleteAll();
        userRepository.deleteAll();
        testPasswordEncoder.reset();
        redisService.reset();
    }

    @Test
    void registrationCommitsUserAndMessageWithCreatedAt() {
        assertTrue(userService.setNewUser("register-ok", "alice", "secret"));

        User user = userRepository.findByAccountId("alice");
        Message message = messageRepository.findByMessageId("register-ok").orElseThrow();
        assertNotNull(user);
        assertTrue(new BCryptPasswordEncoder().matches("secret", user.getPassword()));
        assertNotNull(message.getCreatedAt());
        assertEquals(1, messageRepository.count());
        assertEquals(RedisService.MESSAGE_ID_COMPLETED, redisService.getMessageStatus("register-ok"));
    }

    @Test
    void publicPlayerIdsSurviveReplayLoginAndReverseLookup() {
        assertTrue(userService.setNewUser("register-first", "alice", "secret"));
        String id = userRepository.findByAccountId("alice").getPlayerId();
        assertTrue(id.matches("[1-9][0-9]{11}"));
        assertTrue(userService.setNewUser("register-first", "alice", "secret"));
        assertTrue(userService.checkUser("login-first", "alice", "secret"));
        assertEquals(id, userService.resolvePlayerId("alice").orElseThrow());
        assertEquals("alice", userService.resolveAccountId(id).orElseThrow());
        assertTrue(userService.setNewUser("register-second", "bob", "secret"));
        assertNotEquals(id, userService.resolvePlayerId("bob").orElseThrow());
        assertThrows(DataIntegrityViolationException.class, () -> jdbcTemplate.update(
                "UPDATE users SET player_id = ? WHERE account_id = ?", id, "bob"));
    }

    @Test
    void concurrentLegacyLookupsAssignOnlyOnePersistentPlayerId() throws Exception {
        jdbcTemplate.update("INSERT INTO users (account_id, password) VALUES (?, ?)", "legacy", "original");
        int readers = 4;
        CyclicBarrier start = new CyclicBarrier(readers);
        try (ExecutorService pool = Executors.newFixedThreadPool(readers)) {
            var results = new java.util.ArrayList<Future<String>>();
            for (int i = 0; i < readers; i++) {
                results.add(pool.submit(() -> {
                    start.await(5, TimeUnit.SECONDS);
                    return userService.resolvePlayerId("legacy").orElseThrow();
                }));
            }
            String winner = results.getFirst().get(10, TimeUnit.SECONDS);
            for (Future<String> result : results) {
                assertEquals(winner, result.get(10, TimeUnit.SECONDS));
            }
            assertEquals("legacy", userService.resolveAccountId(winner).orElseThrow());
            assertEquals("original", userRepository.findByAccountId("legacy").getPassword());
            assertEquals(1, userRepository.count());
        }
    }

    @Test
    void invalidOrUnknownIdentityIsNeverCreatedByLookup() {
        assertTrue(userService.resolvePlayerId(null).isEmpty());
        assertTrue(userService.resolvePlayerId(" ").isEmpty());
        assertTrue(userService.resolvePlayerId("absent").isEmpty());
        assertTrue(userService.resolveAccountId(null).isEmpty());
        assertTrue(userService.resolveAccountId("012345678901").isEmpty());
        assertTrue(userService.resolveAccountId("123456789012").isEmpty());
        assertEquals(0, userRepository.count());
    }

    @Test
    void sameMessageIdIsRejectedWhileAnotherRequestOwnsTheRedisClaim() throws Exception {
        CountDownLatch encodingFinished = new CountDownLatch(1);
        CountDownLatch continueRegistration = new CountDownLatch(1);
        testPasswordEncoder.runAfterNextEncode(() -> {
            encodingFinished.countDown();
            try {
                if (!continueRegistration.await(10, TimeUnit.SECONDS)) {
                    throw new IllegalStateException("timed out waiting to continue registration");
                }
            } catch (InterruptedException e) {
                Thread.currentThread().interrupt();
                throw new IllegalStateException("registration test interrupted", e);
            }
        });

        ExecutorService worker = Executors.newSingleThreadExecutor();
        try {
            Future<Boolean> first = worker.submit(
                    () -> userService.setNewUser("same-message", "alice", "secret"));
            assertTrue(encodingFinished.await(5, TimeUnit.SECONDS));
            assertThrows(MessageIdProcessingException.class,
                    () -> userService.setNewUser("same-message", "alice", "secret"));

            continueRegistration.countDown();
            assertTrue(first.get(10, TimeUnit.SECONDS));
            assertEquals(1, userRepository.count());
            assertEquals(1, messageRepository.count());
            assertEquals(RedisService.MESSAGE_ID_COMPLETED, redisService.getMessageStatus("same-message"));
        } finally {
            continueRegistration.countDown();
            worker.shutdownNow();
        }
    }

    @Test
    void retryAfterRedisCompletionWriteFailureRepairsFromMySqlCompletion() {
        redisService.failNextCompletionWrite();

        assertThrows(IllegalStateException.class,
                () -> userService.setNewUser("redis-repair", "alice", "secret"));
        assertNotNull(messageRepository.findByMessageId("redis-repair").orElse(null));
        assertEquals(RedisService.MESSAGE_ID_PROCESSING, redisService.getMessageStatus("redis-repair"));

        assertTrue(userService.setNewUser("redis-repair", "alice", "secret"));
        assertEquals(1, userRepository.count());
        assertEquals(1, messageRepository.count());
        assertEquals(RedisService.MESSAGE_ID_COMPLETED, redisService.getMessageStatus("redis-repair"));
    }

    @Test
    void messageIdConflictAfterPrecheckRollsBackTheNewUser() {
        testPasswordEncoder.runAfterNextEncode(
                () -> messageRepository.saveAndFlush(new Message("already-used-id")));

        assertThrows(DuplicateMessageIdException.class,
                () -> userService.setNewUser("already-used-id", "bob", "secret"));

        assertNull(userRepository.findByAccountId("bob"));
        assertEquals(0, userRepository.count());
        assertEquals(1, messageRepository.count());
        assertEquals(RedisService.MESSAGE_ID_PROCESSING,
                redisService.getMessageStatus("already-used-id"));
    }

    @Test
    void passwordEncodingFailureDoesNotWriteUserOrMessage() {
        testPasswordEncoder.failNextEncoding();

        assertThrows(IllegalStateException.class,
                () -> userService.setNewUser("encode-failed", "alice", "secret"));

        assertNull(userRepository.findByAccountId("alice"));
        assertTrue(messageRepository.findByMessageId("encode-failed").isEmpty());
        assertEquals(RedisService.MESSAGE_ID_UNCOMPLETED,
                redisService.getMessageStatus("encode-failed"));
    }

    @Test
    void nullPasswordIsRejectedByDatabaseWithoutPersistingRequest() {
        assertThrows(DataIntegrityViolationException.class,
                () -> userService.setNewUser("null-password", "alice", null));

        assertNull(userRepository.findByAccountId("alice"));
        assertTrue(messageRepository.findByMessageId("null-password").isEmpty());
        assertEquals(RedisService.MESSAGE_ID_UNCOMPLETED,
                redisService.getMessageStatus("null-password"));
    }

    @Test
    void nullAccountIdIsRejectedByDatabaseAndDoesNotPersistRequest() {
        assertThrows(DataIntegrityViolationException.class,
                () -> userService.setNewUser("null-account", null, "secret"));

        assertEquals(0, userRepository.count());
        assertTrue(messageRepository.findByMessageId("null-account").isEmpty());
        assertEquals(RedisService.MESSAGE_ID_UNCOMPLETED,
                redisService.getMessageStatus("null-account"));
    }

    @Test
    void duplicateAccountReturnsFalseAndStillRecordsItsRequest() {
        assertTrue(userService.setNewUser("register-first", "alice", "secret"));

        assertFalse(userService.setNewUser("register-duplicate", "alice", "another-secret"));

        assertNotNull(messageRepository.findByMessageId("register-duplicate").orElse(null));
        assertEquals(RedisService.MESSAGE_ID_COMPLETED,
                redisService.getMessageStatus("register-duplicate"));
        assertEquals(1, userRepository.count());
        assertEquals(2, messageRepository.count());
    }

    @Test
    void loginSuccessAndFailureBothPersistMessageBeforeReturning() {
        assertTrue(userService.setNewUser("register-login-user", "alice", "secret"));

        assertTrue(userService.checkUser("login-success", "alice", "secret"));
        assertFalse(userService.checkUser("login-failure", "alice", "wrong"));
        assertFalse(userService.checkUser("login-missing-user", "nobody", "secret"));

        assertNotNull(messageRepository.findByMessageId("login-success").orElse(null));
        assertNotNull(messageRepository.findByMessageId("login-failure").orElse(null));
        assertNotNull(messageRepository.findByMessageId("login-missing-user").orElse(null));
        assertEquals(RedisService.MESSAGE_ID_COMPLETED, redisService.getMessageStatus("login-success"));
        assertEquals(RedisService.MESSAGE_ID_COMPLETED, redisService.getMessageStatus("login-failure"));
        assertEquals(RedisService.MESSAGE_ID_COMPLETED, redisService.getMessageStatus("login-missing-user"));
        assertEquals(4, messageRepository.count());
    }

    @Test
    void concurrentRegistrationsForOneAccountCreateOnlyOneUserAndBothMessages() throws Exception {
        testPasswordEncoder.synchronizeNextTwoEncodes();
        ExecutorService workers = Executors.newFixedThreadPool(2);
        try {
            var first = workers.submit(() -> userService.setNewUser("concurrent-1", "alice", "secret"));
            var second = workers.submit(() -> userService.setNewUser("concurrent-2", "alice", "secret"));

            boolean firstCreated = first.get(15, TimeUnit.SECONDS);
            boolean secondCreated = second.get(15, TimeUnit.SECONDS);

            assertNotEquals(firstCreated, secondCreated);
            assertEquals(1, userRepository.count());
            assertEquals(2, messageRepository.count());
            assertNotNull(messageRepository.findByMessageId("concurrent-1").orElse(null));
            assertNotNull(messageRepository.findByMessageId("concurrent-2").orElse(null));
        } finally {
            testPasswordEncoder.clearEncodeBarrier();
            workers.shutdownNow();
        }
    }

    @Test
    void reusingMessageIdReplaysOnlyTheMatchingOperation() {
        assertTrue(userService.setNewUser("same-id", "alice", "secret"));
        testPasswordEncoder.failNextEncoding();

        assertTrue(userService.setNewUser("same-id", "alice", "secret"));
        assertThrows(DuplicateMessageIdException.class,
                () -> userService.checkUser("same-id", "alice", "secret"));

        assertEquals(1, userRepository.count());
        assertEquals(1, messageRepository.count());
    }

    @Test
    void messageCleanupDeletesExpiredRowsAndKeepsRecentRows() {
        LocalDateTime now = LocalDateTime.now();
        messageRepository.saveAndFlush(new Message("expired-message"));
        messageRepository.saveAndFlush(new Message("recent-message"));
        jdbcTemplate.update(
                "UPDATE messages SET created_at = ? WHERE message_id = ?",
                Timestamp.valueOf(now.minusDays(32).minusSeconds(5)),
                "expired-message");
        jdbcTemplate.update(
                "UPDATE messages SET created_at = ? WHERE message_id = ?",
                Timestamp.valueOf(now.minusDays(30)),
                "recent-message");

        assertEquals(1, messageService.deleteMessagesOlderThanRetention());

        assertTrue(messageRepository.findByMessageId("expired-message").isEmpty());
        assertTrue(messageRepository.findByMessageId("recent-message").isPresent());
    }

    @TestConfiguration(proxyBeanMethods = false)
    static class TestBeans {
        @Bean
        MeterRegistry testMeterRegistry() {
            return new SimpleMeterRegistry();
        }

        @Bean
        LimitedDatabaseExecutor limitedDatabaseExecutor(MeterRegistry meterRegistry) {
            return new LimitedDatabaseExecutor(meterRegistry, 10, Duration.ofSeconds(1), 10);
        }

        @Bean
        TestPasswordEncoder passwordEncoder() {
            return new TestPasswordEncoder();
        }

        @Bean
        TestRedisService redisService() {
            return new TestRedisService();
        }
    }

    static class TestRedisService extends RedisService {
        private final java.util.concurrent.ConcurrentMap<String, String> statuses =
                new java.util.concurrent.ConcurrentHashMap<>();
        private final AtomicBoolean failNextCompletion = new AtomicBoolean();

        TestRedisService() {
            super(null);
        }

        @Override
        public String getMessageStatus(String messageId) {
            return statuses.getOrDefault(messageId, MESSAGE_ID_UNCOMPLETED);
        }

        @Override
        public String claimMessageId(String messageId) {
            String state = getMessageStatus(messageId);
            if (MESSAGE_ID_UNCOMPLETED.equals(state)) {
                statuses.put(messageId, MESSAGE_ID_PROCESSING);
                return MESSAGE_ID_CLAIMED + ":owner-token";
            }
            return state;
        }

        @Override
        public boolean renewMessageIdLease(String messageId, String ownerToken) {
            return "owner-token".equals(ownerToken)
                    && MESSAGE_ID_PROCESSING.equals(statuses.getOrDefault(messageId, MESSAGE_ID_UNCOMPLETED));
        }

        @Override
        public boolean releaseMessageIdClaim(String messageId, String ownerToken) {
            if (!MESSAGE_ID_PROCESSING.equals(statuses.getOrDefault(messageId, MESSAGE_ID_UNCOMPLETED))) {
                return false;
            }
            statuses.put(messageId, MESSAGE_ID_UNCOMPLETED);
            return true;
        }

        @Override
        public void markMessageCompleted(String messageId) {
            if (failNextCompletion.compareAndSet(true, false)) {
                throw new IllegalStateException("simulated Redis completion write failure");
            }
            statuses.put(messageId, MESSAGE_ID_COMPLETED);
        }

        void failNextCompletionWrite() {
            failNextCompletion.set(true);
        }

        void reset() {
            statuses.clear();
        }
    }

    static class TestPasswordEncoder implements org.springframework.security.crypto.password.PasswordEncoder {
        private final BCryptPasswordEncoder delegate = new BCryptPasswordEncoder();
        private final AtomicBoolean failNextEncode = new AtomicBoolean();
        private volatile CyclicBarrier encodeBarrier;
        private volatile Runnable afterNextEncode;

        void failNextEncoding() {
            failNextEncode.set(true);
        }

        void synchronizeNextTwoEncodes() {
            encodeBarrier = new CyclicBarrier(2);
        }

        void clearEncodeBarrier() {
            encodeBarrier = null;
        }

        void runAfterNextEncode(Runnable action) {
            afterNextEncode = action;
        }

        void reset() {
            failNextEncode.set(false);
            encodeBarrier = null;
            afterNextEncode = null;
        }

        @Override
        public String encode(CharSequence rawPassword) {
            if (failNextEncode.compareAndSet(true, false)) {
                throw new IllegalStateException("simulated password encoder failure");
            }
            CyclicBarrier barrier = encodeBarrier;
            if (barrier != null) {
                try {
                    barrier.await(10, TimeUnit.SECONDS);
                } catch (Exception e) {
                    throw new IllegalStateException("password encoder test barrier failed", e);
                }
            }
            String encoded = delegate.encode(rawPassword);
            Runnable action = afterNextEncode;
            if (action != null) {
                afterNextEncode = null;
                action.run();
            }
            return encoded;
        }

        @Override
        public boolean matches(CharSequence rawPassword, String encodedPassword) {
            return delegate.matches(rawPassword, encodedPassword);
        }
    }
}
