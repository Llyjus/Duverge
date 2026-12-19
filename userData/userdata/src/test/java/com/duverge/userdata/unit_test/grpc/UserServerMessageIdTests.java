package com.duverge.userdata.unit_test.grpc;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertNull;
import static org.junit.jupiter.api.Assertions.assertTrue;

import com.duverge.userdata.error.DuplicateMessageIdException;
import com.duverge.userdata.grpc.UserServer;
import com.duverge.userdata.service.UserService;
import com.example.userdata.grpc.PlayerIdRequest;
import com.example.userdata.grpc.PlayerIdResponse;
import com.example.userdata.grpc.UserLoginRequest;
import com.example.userdata.grpc.UserLoginResponse;
import com.example.userdata.grpc.UserRegistrationRequest;
import com.example.userdata.grpc.UserRegistrationResponse;
import io.grpc.stub.StreamObserver;
import io.grpc.Status;
import io.micrometer.core.instrument.simple.SimpleMeterRegistry;
import org.junit.jupiter.api.Test;
import org.springframework.transaction.PlatformTransactionManager;
import org.springframework.transaction.TransactionDefinition;
import org.springframework.transaction.TransactionStatus;
import org.springframework.transaction.support.SimpleTransactionStatus;

class UserServerMessageIdTests {

    @Test
    void resolvesPublicIdsInBothDirectionsAndRejectsBadRequests() {
        var server = new UserServer(new SuccessfulUserService(), new SimpleMeterRegistry(), null, null, null, null);
        var forward = new RecordingObserver<PlayerIdResponse>();
        server.resolvePlayerId(PlayerIdRequest.newBuilder().setAccountId("alice").build(), forward);
        assertTrue(forward.completed);
        assertEquals("123456789012", forward.value.getPlayerId());

        var reverse = new RecordingObserver<PlayerIdResponse>();
        server.resolvePlayerId(PlayerIdRequest.newBuilder().setPlayerId(forward.value.getPlayerId()).build(), reverse);
        assertTrue(reverse.completed);
        assertEquals("alice", reverse.value.getAccountId());

        var missing = new RecordingObserver<PlayerIdResponse>();
        server.resolvePlayerId(PlayerIdRequest.newBuilder().setAccountId("unknown").build(), missing);
        assertEquals(Status.Code.NOT_FOUND, Status.fromThrowable(missing.error).getCode());
        var invalid = new RecordingObserver<PlayerIdResponse>();
        server.resolvePlayerId(PlayerIdRequest.newBuilder().setPlayerId("123").build(), invalid);
        assertEquals(Status.Code.INVALID_ARGUMENT, Status.fromThrowable(invalid.error).getCode());
    }

    @Test
    void echoesMessageIdForLoginAndRegistrationResponses() {
        var server = new UserServer(new SuccessfulUserService(), new SimpleMeterRegistry(), null, null, null, null);
        var loginObserver = new RecordingObserver<UserLoginResponse>();
        var registrationObserver = new RecordingObserver<UserRegistrationResponse>();

        server.userLogin(UserLoginRequest.newBuilder()
                .setMessageId("login-request-1")
                .setAccountId("alice")
                .setPassword("test")
                .build(), loginObserver);
        server.userRegistration(UserRegistrationRequest.newBuilder()
                .setMessageId("register-request-1")
                .setAccountId("bob")
                .setPassword("test")
                .build(), registrationObserver);

        assertNull(loginObserver.error);
        assertTrue(loginObserver.completed);
        assertEquals("login-request-1", loginObserver.value.getMessageId());
        assertNull(registrationObserver.error);
        assertTrue(registrationObserver.completed);
        assertEquals("register-request-1", registrationObserver.value.getMessageId());
    }

    @Test
    void mapsDuplicateMessageIdToAlreadyExistsForLoginAndRegistration() {
        var server = new UserServer(new DuplicateMessageIdUserService(), new SimpleMeterRegistry(), null, null, null, null);
        var loginObserver = new RecordingObserver<UserLoginResponse>();
        var registrationObserver = new RecordingObserver<UserRegistrationResponse>();

        server.userLogin(UserLoginRequest.newBuilder()
                .setMessageId("duplicate-login")
                .setAccountId("alice")
                .setPassword("test")
                .build(), loginObserver);
        server.userRegistration(UserRegistrationRequest.newBuilder()
                .setMessageId("duplicate-register")
                .setAccountId("alice")
                .setPassword("test")
                .build(), registrationObserver);

        assertEquals(Status.ALREADY_EXISTS.getCode(), Status.fromThrowable(loginObserver.error).getCode());
        assertEquals(Status.ALREADY_EXISTS.getCode(), Status.fromThrowable(registrationObserver.error).getCode());
        assertNull(loginObserver.value);
        assertNull(registrationObserver.value);
    }

    private static final class SuccessfulUserService extends UserService {
        private SuccessfulUserService() {
            super(null, null, null, null, null, null, new TestTransactionManager());
        }

        @Override
        public java.util.Optional<String> resolvePlayerId(String accountId) {
            return java.util.Optional.of("123456789012").filter(id -> "alice".equals(accountId));
        }

        @Override
        public java.util.Optional<String> resolveAccountId(String playerId) {
            return java.util.Optional.of("alice").filter(account -> "123456789012".equals(playerId));
        }

        @Override
        public boolean checkUser(String messageId, String accountId, String password) {
            return true;
        }

        @Override
        public LoginOutcome checkUserWithResponse(String messageId, String accountId, String password) {
            return new LoginOutcome(true, "stable-session-id");
        }

        @Override
        public boolean setNewUser(String messageId, String accountId, String password) {
            return true;
        }
    }

    private static final class DuplicateMessageIdUserService extends UserService {
        private DuplicateMessageIdUserService() {
            super(null, null, null, null, null, null, new TestTransactionManager());
        }

        @Override
        public boolean checkUser(String messageId, String accountId, String password) {
            throw new DuplicateMessageIdException("duplicate", null);
        }

        @Override
        public LoginOutcome checkUserWithResponse(String messageId, String accountId, String password) {
            throw new DuplicateMessageIdException("duplicate", null);
        }

        @Override
        public boolean setNewUser(String messageId, String accountId, String password) {
            throw new DuplicateMessageIdException("duplicate", null);
        }
    }

    private static final class RecordingObserver<T> implements StreamObserver<T> {
        private T value;
        private Throwable error;
        private boolean completed;

        @Override
        public void onNext(T value) {
            this.value = value;
        }

        @Override
        public void onError(Throwable error) {
            this.error = error;
        }

        @Override
        public void onCompleted() {
            completed = true;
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
