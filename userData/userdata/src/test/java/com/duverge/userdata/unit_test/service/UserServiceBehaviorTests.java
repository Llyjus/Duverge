package com.duverge.userdata.unit_test.service;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertNull;
import static org.junit.jupiter.api.Assertions.assertSame;
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.junit.jupiter.api.Assertions.assertTrue;

import java.lang.reflect.Proxy;
import java.time.Duration;
import java.util.HashMap;
import java.util.Map;
import java.util.Optional;
import java.util.concurrent.CountDownLatch;
import java.util.concurrent.TimeUnit;
import java.util.concurrent.atomic.AtomicInteger;
import java.util.concurrent.atomic.AtomicReference;

import org.hibernate.exception.ConstraintViolationException;
import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;
import org.springframework.dao.DataIntegrityViolationException;
import org.springframework.security.crypto.password.PasswordEncoder;
import org.springframework.transaction.PlatformTransactionManager;
import org.springframework.transaction.TransactionDefinition;
import org.springframework.transaction.TransactionStatus;
import org.springframework.transaction.support.SimpleTransactionStatus;

import com.duverge.userdata.entity.Message;
import com.duverge.userdata.entity.User;
import com.duverge.userdata.error.DuplicateMessageIdException;
import com.duverge.userdata.error.MessageIdStateException;
import com.duverge.userdata.internal.infra.LimitedDatabaseExecutor;
import com.duverge.userdata.internal.infra.redis.RedisService;
import com.duverge.userdata.repository.MessageRepository;
import com.duverge.userdata.repository.UserRepository;
import com.duverge.userdata.service.IdempotencyService;
import com.duverge.userdata.service.MessageService;
import com.duverge.userdata.service.UserService;

import io.micrometer.core.instrument.simple.SimpleMeterRegistry;

class UserServiceBehaviorTests {
    private SimpleMeterRegistry meterRegistry;
    private FakeUserRepository users;
    private FakeMessageRepository messages;
    private FakeRedisService redis;
    private StubPasswordEncoder passwordEncoder;
    private UserService service;

    @BeforeEach
    void setUp() {
        meterRegistry = new SimpleMeterRegistry();
        users = new FakeUserRepository();
        messages = new FakeMessageRepository();
        redis = new FakeRedisService();
        passwordEncoder = new StubPasswordEncoder();
        var executor = new LimitedDatabaseExecutor(meterRegistry, 4, Duration.ofSeconds(1), 4);
        var messageService = new MessageService(messages.proxy(), meterRegistry, executor);
        service = new UserService(
                users.proxy(),
                meterRegistry,
                passwordEncoder,
                executor,
                messageService,
                new IdempotencyService(redis),
                new TestTransactionManager());
    }

    @Test
    void createsUserAndMarksMessageCompleted() {
        assertTrue(service.setNewUser("register-1", "alice", "secret"));

        User user = users.byAccount.get("alice");
        assertEquals("encoded:secret", user.getPassword());
        assertTrue(messages.byId.containsKey("register-1"));
        assertEquals(RedisService.MESSAGE_ID_COMPLETED, redis.status.get("register-1"));
        assertEquals(1, passwordEncoder.encodeCalls);
    }

    @Test
    void playerIdCollisionRetriesRegistrationWithoutRehashingOrDuplicatingTheMessage() {
        AtomicInteger attempts = new AtomicInteger();
        users.save = user -> {
            if (attempts.incrementAndGet() == 1) {
                throw integrityViolation("uk_users_player_id");
            }
            users.byAccount.put(user.getAccountId(), user);
            return user;
        };

        assertTrue(service.setNewUser("collision", "alice", "secret"));
        assertEquals(2, attempts.get());
        assertEquals(1, passwordEncoder.encodeCalls);
        assertEquals(1, messages.byId.size());
        assertTrue(users.byAccount.get("alice").getPlayerId().matches("[1-9][0-9]{11}"));
    }

    @Test
    void repeatedPlayerIdCollisionIsBoundedAndReleasesClaim() {
        AtomicInteger attempts = new AtomicInteger();
        users.save = user -> {
            attempts.incrementAndGet();
            throw integrityViolation("uk_users_player_id");
        };

        assertThrows(DataIntegrityViolationException.class,
                () -> service.setNewUser("collision", "alice", "secret"));
        assertEquals(3, attempts.get());
        assertTrue(messages.byId.isEmpty());
        assertEquals(RedisService.MESSAGE_ID_UNCOMPLETED, redis.status.get("collision"));
    }

    @Test
    void existingAccountReturnsFalseAndStillPersistsMessage() {
        User existing = user("alice", "encoded:old");
        users.byAccount.put("alice", existing);

        assertFalse(service.setNewUser("register-duplicate", "alice", "secret"));

        assertSame(existing, users.byAccount.get("alice"));
        assertTrue(messages.byId.containsKey("register-duplicate"));
        assertEquals(RedisService.MESSAGE_ID_COMPLETED, redis.status.get("register-duplicate"));
        assertEquals(0, passwordEncoder.encodeCalls);
    }

    @Test
    void duplicateRegistrationReplaysPersistedResultWithoutEncodingOrCreatingAgain() {
        assertTrue(service.setNewUser("register-replay", "alice", "secret"));
        User created = users.byAccount.get("alice");
        int encodes = passwordEncoder.encodeCalls;

        assertTrue(service.setNewUser("register-replay", "alice", "secret"));

        assertSame(created, users.byAccount.get("alice"));
        assertEquals(encodes, passwordEncoder.encodeCalls);
        assertEquals("register", messages.byId.get("register-replay").getOperationType());
        assertEquals(Boolean.TRUE, messages.byId.get("register-replay").getOperationResult());
    }

    @Test
    void accountCreatedBetweenInitialAndTransactionalChecksIsNotRecreated() {
        User concurrentUser = user("alice", "encoded:other");
        AtomicInteger lookups = new AtomicInteger();
        users.findByAccount = accountId -> lookups.incrementAndGet() == 1 ? null : concurrentUser;

        assertFalse(service.setNewUser("register-race", "alice", "secret"));

        assertEquals(2, lookups.get());
        assertTrue(users.byAccount.isEmpty());
        assertTrue(messages.byId.containsKey("register-race"));
        assertEquals(RedisService.MESSAGE_ID_COMPLETED, redis.status.get("register-race"));
    }

    @Test
    void accountUniqueConstraintRaceReturnsFalseWhenConcurrentUserExists() {
        User concurrentUser = user("alice", "encoded:other");
        users.save = user -> {
            users.byAccount.put(user.getAccountId(), concurrentUser);
            throw integrityViolation("uk_users_account_id");
        };

        assertFalse(service.setNewUser("register-constraint-race", "alice", "secret"));

        assertSame(concurrentUser, users.byAccount.get("alice"));
        assertTrue(messages.byId.containsKey("register-constraint-race"));
        assertEquals(RedisService.MESSAGE_ID_COMPLETED, redis.status.get("register-constraint-race"));
    }

    @Test
    void accountConstraintFailureWithoutConcurrentUserIsRethrown() {
        DataIntegrityViolationException failure = integrityViolation("uk_users_account_id");
        users.save = user -> {
            throw failure;
        };

        assertSame(failure, assertThrows(
                DataIntegrityViolationException.class,
                () -> service.setNewUser("register-unconfirmed-race", "alice", "secret")));

        assertFalse(messages.byId.containsKey("register-unconfirmed-race"));
        assertEquals(RedisService.MESSAGE_ID_UNCOMPLETED, redis.status.get("register-unconfirmed-race"));
    }

    @Test
    void unrelatedDatabaseConstraintFailureIsNotTreatedAsDuplicateAccount() {
        DataIntegrityViolationException failure = integrityViolation("uk_messages_id");
        users.save = user -> {
            throw failure;
        };

        assertSame(failure, assertThrows(
                DataIntegrityViolationException.class,
                () -> service.setNewUser("register-failure", "alice", "secret")));

        assertTrue(users.byAccount.isEmpty());
        assertEquals(RedisService.MESSAGE_ID_UNCOMPLETED, redis.status.get("register-failure"));
    }

    @Test
    void completedMessageIdIsRejectedBeforeDatabaseWork() {
        redis.status.put("already-processed", RedisService.MESSAGE_ID_COMPLETED);

        assertThrows(DuplicateMessageIdException.class,
                () -> service.setNewUser("already-processed", "alice", "secret"));
        assertEquals(0, users.findCalls);
        assertEquals(0, passwordEncoder.encodeCalls);
    }

    @Test
    void checksExistingMissingAndIncorrectUsersAndRecordsEveryRequest() {
        users.byAccount.put("alice", user("alice", "encoded:secret"));

        assertTrue(service.checkUser("login-success", "alice", "secret"));
        assertFalse(service.checkUser("login-wrong-password", "alice", "wrong"));
        assertFalse(service.checkUser("login-missing-user", "nobody", "secret"));

        assertEquals(2, passwordEncoder.matchesCalls);
        for (String messageId : new String[] {"login-success", "login-wrong-password", "login-missing-user"}) {
            assertTrue(messages.byId.containsKey(messageId));
            assertEquals(RedisService.MESSAGE_ID_COMPLETED, redis.status.get(messageId));
        }
    }

    @Test
    void duplicateLoginMessageIdIsRejectedBeforeReadingUser() {
        redis.status.put("duplicate-login", RedisService.MESSAGE_ID_COMPLETED);

        assertThrows(DuplicateMessageIdException.class,
                () -> service.checkUser("duplicate-login", "alice", "secret"));
        assertEquals(0, users.findCalls);
        assertFalse(messages.byId.containsKey("duplicate-login"));
    }

    @Test
    void duplicateLoginReplaysSuccessAndGeneratesAFreshSessionId() {
        users.byAccount.put("alice", user("alice", "encoded:secret"));

        UserService.LoginOutcome first = service.checkUserWithResponse("login-replay", "alice", "secret");
        UserService.LoginOutcome replay = service.checkUserWithResponse("login-replay", "alice", "secret");

        assertTrue(first.result());
        assertTrue(replay.result());
        assertTrue(replay.sessionId() != null && !replay.sessionId().isBlank());
        assertEquals(1, passwordEncoder.matchesCalls);
        assertFalse(first.sessionId().equals(replay.sessionId()));
    }

    @Test
    void setUserAndReadMethodsHandleFoundAndMissingRecords() {
        User existing = user("alice", "encoded:secret");
        users.byAccount.put("alice", existing);
        users.byIdResult.set(Optional.of(existing));

        assertTrue(service.setUser("alice"));
        assertFalse(service.setUser("missing"));
        assertSame(existing, service.getUser("alice"));
        assertNull(service.getUser("missing"));
        assertSame(existing, service.getUserById(7L));

        users.byIdResult.set(Optional.empty());
        assertNull(service.getUserById(999L));
    }

    @Test
    void failedMessagePersistenceDoesNotMarkRequestCompleted() {
        messages.save = message -> {
            throw new IllegalStateException("database unavailable");
        };

        assertThrows(IllegalStateException.class,
                () -> service.setNewUser("register-message-failure", "alice", "secret"));

        assertEquals(RedisService.MESSAGE_ID_UNCOMPLETED, redis.status.get("register-message-failure"));
    }

    @Test
    void failedLoginReplayNeverIssuesASessionOrRechecksCredentials() {
        messages.byId.put("denied", new Message("denied", "login", false));
        var result = service.checkUserWithResponse("denied", "alice", "secret");
        assertFalse(result.result());
        assertEquals("", result.sessionId());
        assertEquals(0, users.findCalls);
        assertEquals(RedisService.MESSAGE_ID_COMPLETED, redis.status.get("denied"));
    }

    @Test
    void replayRequiresMatchingOperationAndNonNullResult() {
        for (String operation : new String[] {"register", "login"}) {
            messages.byId.put(operation, new Message(operation, operation, false) {
                @Override
                public Boolean getOperationResult() {
                    return null;
                }
            });
            assertThrows(DuplicateMessageIdException.class, () -> service.setNewUser(operation, "alice", "secret"));
            assertThrows(DuplicateMessageIdException.class, () -> service.checkUser(operation, "alice", "secret"));
        }
        assertEquals(0, users.findCalls);
        assertTrue(redis.status.isEmpty());
    }

    @Test
    void concurrentCommitWinsWhenOurMessageInsertFails() {
        messages.save = message -> {
            messages.byId.put(message.getMessageId(), new Message(message.getMessageId(), "login", true));
            throw integrityViolation("uk_messages_id");
        };
        var result = service.checkUserWithResponse("race", "alice", "secret");
        assertTrue(result.result());
        assertFalse(result.sessionId().isBlank());
        assertEquals(RedisService.MESSAGE_ID_COMPLETED, redis.status.get("race"));
    }

    @Test
    void acknowledgedButMissingMessageReleasesClaimForRetry() {
        messages.save = message -> message;
        assertThrows(MessageIdStateException.class, () -> service.checkUser("missing", "alice", "secret"));
        assertEquals(RedisService.MESSAGE_ID_UNCOMPLETED, redis.status.get("missing"));
    }

    @Test
    void transientRenewalFailureDoesNotCancelTheNextHeartbeat() {
        var renewed = new CountDownLatch(1);
        var attempts = new AtomicInteger();
        redis.renew = (id, owner) -> {
            if (attempts.incrementAndGet() == 1) {
                throw new IllegalStateException("temporary Redis outage");
            }
            if ("slow-login".equals(id) && "owner-token".equals(owner)) {
                renewed.countDown();
            }
            return true;
        };
        users.findByAccount = account -> {
            try {
                assertTrue(renewed.await(RedisService.MESSAGE_ID_LEASE_DURATION.toMillis(), TimeUnit.MILLISECONDS),
                        "lease renewal did not recover before expiry");
            } catch (InterruptedException interrupted) {
                Thread.currentThread().interrupt();
                throw new AssertionError(interrupted);
            }
            return user(account, "encoded:secret");
        };

        assertTrue(service.checkUser("slow-login", "alice", "secret"));
        assertEquals(RedisService.MESSAGE_ID_COMPLETED, redis.status.get("slow-login"));
        assertEquals(1, passwordEncoder.matchesCalls);
    }

    private static User user(String accountId, String password) {
        User user = new User();
        user.setAccountId(accountId);
        user.setPassword(password);
        return user;
    }

    private static DataIntegrityViolationException integrityViolation(String constraint) {
        return new DataIntegrityViolationException(
                "constraint violation",
                new ConstraintViolationException("duplicate", null, constraint));
    }

    private static final class FakeUserRepository {
        private final Map<String, User> byAccount = new HashMap<>();
        private final AtomicReference<Optional<User>> byIdResult = new AtomicReference<>(Optional.empty());
        private int findCalls;
        private java.util.function.Function<String, User> findByAccount;
        private java.util.function.Function<User, User> save;

        private FakeUserRepository() {
            findByAccount = byAccount::get;
            save = user -> {
                byAccount.put(user.getAccountId(), user);
                return user;
            };
        }

        private UserRepository proxy() {
            return (UserRepository) Proxy.newProxyInstance(
                    UserRepository.class.getClassLoader(),
                    new Class<?>[] { UserRepository.class },
                    (proxy, method, args) -> switch (method.getName()) {
                        case "findByAccountId" -> {
                            findCalls++;
                            yield findByAccount.apply((String) args[0]);
                        }
                        case "findById" -> byIdResult.get();
                        case "save" -> save.apply((User) args[0]);
                        case "toString" -> "UserRepositoryStub";
                        case "hashCode" -> System.identityHashCode(proxy);
                        case "equals" -> proxy == args[0];
                        default -> throw new UnsupportedOperationException("Unexpected repository call: " + method.getName());
                    });
        }
    }

    private static final class FakeMessageRepository {
        private final Map<String, Message> byId = new HashMap<>();
        private java.util.function.Function<Message, Message> save = message -> {
            byId.put(message.getMessageId(), message);
            return message;
        };

        private MessageRepository proxy() {
            return (MessageRepository) Proxy.newProxyInstance(
                    MessageRepository.class.getClassLoader(),
                    new Class<?>[] { MessageRepository.class },
                    (proxy, method, args) -> switch (method.getName()) {
                        case "findByMessageId" -> Optional.ofNullable(byId.get((String) args[0]));
                        case "saveAndFlush" -> save.apply((Message) args[0]);
                        case "deleteCreatedBefore" -> 0;
                        case "toString" -> "MessageRepositoryStub";
                        case "hashCode" -> System.identityHashCode(proxy);
                        case "equals" -> proxy == args[0];
                        default -> throw new UnsupportedOperationException("Unexpected repository call: " + method.getName());
                    });
        }
    }

    private static final class FakeRedisService extends RedisService {
        private final Map<String, String> status = new HashMap<>();

        private java.util.function.BiPredicate<String, String> renew;

        private FakeRedisService() {
            super(null);
        }

        @Override
        public String getMessageStatus(String messageId) {
            return status.getOrDefault(messageId, MESSAGE_ID_UNCOMPLETED);
        }

        @Override
        public String claimMessageId(String messageId) {
            String current = getMessageStatus(messageId);
            if (MESSAGE_ID_UNCOMPLETED.equals(current)) {
                status.put(messageId, MESSAGE_ID_PROCESSING);
                return MESSAGE_ID_CLAIMED + ":owner-token";
            }
            return current;
        }

        @Override
        public boolean renewMessageIdLease(String messageId, String ownerToken) {
            if (renew != null) {
                return renew.test(messageId, ownerToken);
            }
            return "owner-token".equals(ownerToken)
                    && MESSAGE_ID_PROCESSING.equals(status.getOrDefault(messageId, MESSAGE_ID_UNCOMPLETED));
        }

        @Override
        public boolean releaseMessageIdClaim(String messageId, String ownerToken) {
            if (!MESSAGE_ID_PROCESSING.equals(status.getOrDefault(messageId, MESSAGE_ID_UNCOMPLETED))) {
                return false;
            }
            status.put(messageId, MESSAGE_ID_UNCOMPLETED);
            return true;
        }

        @Override
        public void markMessageCompleted(String messageId) {
            status.put(messageId, MESSAGE_ID_COMPLETED);
        }
    }

    private static final class StubPasswordEncoder implements PasswordEncoder {
        private int encodeCalls;
        private int matchesCalls;

        @Override
        public String encode(CharSequence rawPassword) {
            encodeCalls++;
            return "encoded:" + rawPassword;
        }

        @Override
        public boolean matches(CharSequence rawPassword, String encodedPassword) {
            matchesCalls++;
            return ("encoded:" + rawPassword).equals(encodedPassword);
        }
    }

    private static final class TestTransactionManager implements PlatformTransactionManager {
        @Override
        public TransactionStatus getTransaction(TransactionDefinition definition) {
            return new SimpleTransactionStatus();
        }

        @Override
        public void commit(TransactionStatus status) {
        }

        @Override
        public void rollback(TransactionStatus status) {
        }
    }
}
