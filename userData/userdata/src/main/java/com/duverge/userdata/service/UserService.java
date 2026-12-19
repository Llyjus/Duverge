package com.duverge.userdata.service;

import java.security.SecureRandom;
import java.util.Optional;
import java.util.concurrent.Executors;
import java.util.concurrent.ScheduledExecutorService;
import java.util.concurrent.ScheduledFuture;
import java.util.concurrent.ThreadFactory;
import java.util.concurrent.TimeUnit;
import java.util.function.Function;
import java.util.function.Supplier;

import org.springframework.dao.DataIntegrityViolationException;
import org.springframework.security.crypto.password.PasswordEncoder;
import org.springframework.stereotype.Service;
import org.springframework.transaction.PlatformTransactionManager;
import org.springframework.transaction.support.TransactionTemplate;

import com.duverge.userdata.entity.User;
import com.duverge.userdata.entity.Message;
import com.duverge.userdata.error.DatabaseConstraintClassifier;
import com.duverge.userdata.error.DuplicateMessageIdException;
import com.duverge.userdata.error.MessageIdStateException;
import com.duverge.userdata.internal.infra.LimitedDatabaseExecutor;
import com.duverge.userdata.internal.infra.redis.RedisService;
import com.duverge.userdata.repository.UserRepository;

import io.micrometer.core.instrument.MeterRegistry;
import io.micrometer.core.instrument.Timer;

@Service
public class UserService {

    private static final SecureRandom PLAYER_IDS = new SecureRandom();

    private static final long LEASE_RENEW_INTERVAL_MILLIS =
            RedisService.MESSAGE_ID_LEASE_DURATION.toMillis() / 3;
    private static final ScheduledExecutorService LEASE_RENEWER = Executors.newScheduledThreadPool(1,
            new ThreadFactory() {
                @Override
                public Thread newThread(Runnable task) {
                    Thread thread = new Thread(task, "userdata-message-lease-renewer");
                    thread.setDaemon(true);
                    return thread;
                }
            });

    final UserRepository userRepository;
    private final MeterRegistry meterRegistry;
    private final PasswordEncoder passwordEncoder;
    private final LimitedDatabaseExecutor databaseExecutor;
    private final MessageService messageService;
    private final IdempotencyService idempotencyService;
    private final TransactionTemplate transactionTemplate;
    public UserService(
            UserRepository userRepository,
            MeterRegistry meterRegistry,
            PasswordEncoder passwordEncoder,
            LimitedDatabaseExecutor databaseExecutor,
            MessageService messageService,
            IdempotencyService idempotencyService,
            PlatformTransactionManager transactionManager) {
        this.userRepository = userRepository;
        this.meterRegistry = meterRegistry;
        this.passwordEncoder = passwordEncoder;
        this.databaseExecutor = databaseExecutor;
        this.messageService = messageService;
        this.idempotencyService = idempotencyService;
        this.transactionTemplate = new TransactionTemplate(transactionManager);
    }

    public boolean setNewUser(String messageId, String accountId, String password) {
        return executeWithMessageId(
                messageId,
                () -> setNewUserClaimed(messageId, accountId, password),
                this::replayRegistration);
    }

    private boolean setNewUserClaimed(String messageId, String accountId, String password) {
        User existingUser = timedDatabase(
                "find_by_account_id", () -> userRepository.findByAccountId(accountId));
        if (existingUser != null) {
            persistMessage(messageId, "register", false);
            return false;
        }

        // Hash before opening the database transaction so BCrypt does not hold
        // a JDBC connection while it runs.
        String encodedPassword = passwordEncoder.encode(password);
        try {
            return retryPlayerIdCollision(() -> admittedTransaction(transactionStatus -> {
                User concurrentlyCreated = timedDatabase(
                        "find_by_account_id", () -> userRepository.findByAccountId(accountId));
                if (concurrentlyCreated != null) {
                    messageService.createMessage(messageId, "register", false);
                    return false;
                }

                User user = new User(newPlayerId());
                user.setAccountId(accountId);
                user.setPassword(encodedPassword);
                timedDatabase("save", () -> userRepository.save(user));
                messageService.createMessage(messageId, "register", true);
                return true;
            }));
        } catch (DataIntegrityViolationException e) {
            // Only the account constraint indicates a concurrent registration.
            // Other integrity errors (including Message ID conflicts) must not
            // be mistaken for an already-registered account.
            if (!DatabaseConstraintClassifier.violates(e, "uk_users_account_id")) {
                throw e;
            }
            User concurrentlyCreated = timedDatabase(
                    "find_by_account_id", () -> userRepository.findByAccountId(accountId));
            if (concurrentlyCreated == null) {
                throw e;
            }
            persistMessage(messageId, "register", false);
            return false;
        }
    }

    private static String newPlayerId() {
        return Long.toString(PLAYER_IDS.nextLong(100_000_000_000L, 1_000_000_000_000L));
    }

    // Retry outside the failed transaction, keeping password hashing and the message claim intact.
    private static <T> T retryPlayerIdCollision(Supplier<T> operation) {
        for (int attempt = 1; ; attempt++) {
            try {
                return operation.get();
            } catch (DataIntegrityViolationException failure) {
                if (attempt >= 3 || !DatabaseConstraintClassifier.violates(failure, "uk_users_player_id")) {
                    throw failure;
                }
            }
        }
    }

    public Optional<String> resolvePlayerId(String accountId) {
        if (accountId == null || accountId.isBlank()) {
            return Optional.empty();
        }
        var identity = timedDatabase("find_identity", () -> userRepository.findIdentityByAccountId(accountId));
        return identity.flatMap(row -> {
            if (row.getPlayerId() != null) {
                return Optional.of(row.getPlayerId());
            }
            // Concurrent readers and the migration may race to populate an old account.
            // Only fill NULL, then fetch the committed winner in a fresh read.
            retryPlayerIdCollision(() -> admittedTransaction(status ->
                    userRepository.assignPlayerIdIfAbsent(row.getId(), newPlayerId())));
            return timedDatabase("find_identity", () -> userRepository.findIdentityByAccountId(accountId))
                    .map(UserRepository.Identity::getPlayerId);
        });
    }

    public Optional<String> resolveAccountId(String playerId) {
        if (playerId == null || !playerId.matches("[1-9][0-9]{11}")) {
            return Optional.empty();
        }
        return timedDatabase("find_account_id", () -> userRepository.findAccountIdByPlayerId(playerId));
    }

    public boolean setUser(String accountId) {
        User user = timedDatabase("find_by_account_id", () -> userRepository.findByAccountId(accountId));
        if (user == null) {
            return false;
        }
        user.setAccountId(accountId);
        // deal with false of connection
        return true;
    }

    public boolean checkUser(String messageId, String accountId, String password) {
        return checkUserWithResponse(messageId, accountId, password).result();
    }

    public LoginOutcome checkUserWithResponse(String messageId, String accountId, String password) {
        return executeWithMessageId(
                messageId,
                () -> checkUserClaimed(messageId, accountId, password),
                this::replayLogin);
    }

    private LoginOutcome checkUserClaimed(String messageId, String accountId, String password) {
        User user = timedDatabase("find_by_account_id", () -> userRepository.findByAccountId(accountId));
        boolean valid = user != null && passwordEncoder.matches(password, user.getPassword());
        String sessionId = valid ? com.duverge.userdata.internal.RandomSession.generateSessionID() : "";

        // Login only reads the user row. Persist its message record in a short
        // transaction after password verification and before returning.
        persistMessage(messageId, "login", valid);
        return new LoginOutcome(valid, sessionId);
    }

    // Acquire admission before borrowing a JDBC connection and keep it
    // through commit/rollback so readers and writers use the same lock order.
    private <T> T admittedTransaction(org.springframework.transaction.support.TransactionCallback<T> callback) {
        return databaseExecutor.execute(() -> transactionTemplate.execute(callback));
    }

    private void persistMessage(String messageId, String operationType, boolean result) {
        admittedTransaction(transactionStatus -> {
            messageService.createMessage(messageId, operationType, result);
            return null;
        });
    }

    private <T> T executeWithMessageId(
            String messageId,
            java.util.function.Supplier<T> operation,
            Function<Message, T> replay) {
        idempotencyService.validateMessageId(messageId);

        var existingMessage = messageService.findByMessageId(messageId);
        if (existingMessage.isPresent()) {
            T response = replay.apply(existingMessage.get());
            idempotencyService.markMessageCompleted(messageId);
            return response;
        }

        String ownerToken = idempotencyService.ensureNewMessageId(messageId);
        ScheduledFuture<?> leaseRenewal = LEASE_RENEWER.scheduleAtFixedRate(
                () -> {
                    try {
                        idempotencyService.renewMessageIdLease(messageId, ownerToken);
                    } catch (RuntimeException ignored) {
                        // The next heartbeat may recover; owner-token checks
                        // prevent an expired lease from affecting a new owner.
                    }
                },
                LEASE_RENEW_INTERVAL_MILLIS,
                LEASE_RENEW_INTERVAL_MILLIS,
                TimeUnit.MILLISECONDS);
        T result;
        try {
            result = operation.get();
        } catch (RuntimeException operationFailure) {
            leaseRenewal.cancel(false);
            try {
                if (messageService.findByMessageId(messageId).isPresent()) {
                    // This can happen if another writer committed the same ID
                    // after our initial check but before our business transaction.
                    T response = replay.apply(messageService.findByMessageId(messageId).orElseThrow());
                    idempotencyService.markMessageCompleted(messageId);
                    return response;
                } else {
                    idempotencyService.releaseMessageIdClaim(messageId, ownerToken);
                }
            } catch (RuntimeException recoveryFailure) {
                operationFailure.addSuppressed(recoveryFailure);
            }
            throw operationFailure;
        }
        leaseRenewal.cancel(false);

        var persistedMessage = messageService.findByMessageId(messageId);
        if (persistedMessage.isEmpty()) {
            idempotencyService.releaseMessageIdClaim(messageId, ownerToken);
            throw new MessageIdStateException("UserData operation did not persist its Message ID");
        }
        // MySQL completion is committed by the operation before Redis is updated.
        // If this write fails, leave Redis as processing so a retry can repair it
        // from the authoritative MySQL completion row.
        idempotencyService.markMessageCompleted(messageId);
        return result;
    }

    private boolean replayRegistration(Message message) {
        if (!"register".equals(message.getOperationType()) || message.getOperationResult() == null) {
            throw new DuplicateMessageIdException("Message ID has no replayable registration result", null);
        }
        return message.getOperationResult();
    }

    private LoginOutcome replayLogin(Message message) {
        if (!"login".equals(message.getOperationType()) || message.getOperationResult() == null) {
            throw new DuplicateMessageIdException("Message ID has no replayable login result", null);
        }
        String sessionId = message.getOperationResult()
                ? com.duverge.userdata.internal.RandomSession.generateSessionID()
                : "";
        return new LoginOutcome(message.getOperationResult(), sessionId);
    }

    public record LoginOutcome(boolean result, String sessionId) { }

    public User getUser(String accountId) {
        return timedDatabase("find_by_account_id", () -> userRepository.findByAccountId(accountId));
    }

    public User getUserById(Long id) {
        return timedDatabase("find_by_id", () -> userRepository.findById(id).orElse(null));
    }

    private <T> T timedDatabase(String operation, java.util.function.Supplier<T> action) {
        return databaseExecutor.execute(() -> Timer.builder("userdata.database.operation")
                .description("User database operation duration")
                .tag("operation", operation)
                .register(meterRegistry)
                .record(action));
    }
}
