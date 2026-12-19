package com.duverge.userdata.unit_test.service;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertNotNull;
import static org.junit.jupiter.api.Assertions.assertSame;
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.junit.jupiter.api.Assertions.assertTrue;

import java.lang.reflect.Proxy;
import java.time.LocalDateTime;
import java.util.Optional;
import java.util.concurrent.atomic.AtomicReference;

import org.hibernate.exception.ConstraintViolationException;
import org.junit.jupiter.api.Test;
import org.springframework.dao.DataIntegrityViolationException;

import com.duverge.userdata.entity.Message;
import com.duverge.userdata.error.DuplicateMessageIdException;
import com.duverge.userdata.internal.infra.LimitedDatabaseExecutor;
import com.duverge.userdata.repository.MessageRepository;
import com.duverge.userdata.service.MessageService;

import io.micrometer.core.instrument.simple.SimpleMeterRegistry;

class MessageServiceTests {

    @Test
    void findsMessageAndRecordsDatabaseTimer() {
        var registry = new SimpleMeterRegistry();
        var expected = new Message("message-1");
        var repository = repository(new RepositoryBehavior() {
            @Override
            public Optional<Message> findByMessageId(String messageId) {
                assertEquals("message-1", messageId);
                return Optional.of(expected);
            }
        });
        var service = service(repository, registry);

        assertSame(expected, service.findByMessageId("message-1").orElseThrow());
        assertEquals(1, registry.get("userdata.database.operation")
                .tag("operation", "find_by_message_id").timer().count());
    }

    @Test
    void returnsEmptyWhenMessageDoesNotExist() {
        var repository = repository(new RepositoryBehavior() {
            @Override
            public Optional<Message> findByMessageId(String messageId) {
                return Optional.empty();
            }
        });

        assertTrue(service(repository, new SimpleMeterRegistry()).findByMessageId("missing").isEmpty());
    }

    @Test
    void createsMessageAndRecordsSaveTimer() {
        var registry = new SimpleMeterRegistry();
        var persisted = new AtomicReference<Message>();
        var repository = repository(new RepositoryBehavior() {
            @Override
            public Message saveAndFlush(Message message) {
                persisted.set(message);
                return message;
            }
        });

        Message created = service(repository, registry).createMessage("message-2");

        assertSame(persisted.get(), created);
        assertEquals("message-2", created.getMessageId());
        assertNotNull(created.getCreatedAt());
        assertEquals(1, registry.get("userdata.database.operation")
                .tag("operation", "save").timer().count());
    }

    @Test
    void mapsOnlyNamedMessageIdConstraintViolationToDuplicateMessageId() {
        var duplicate = new DataIntegrityViolationException(
                "duplicate", new ConstraintViolationException("duplicate", null, "uk_messages_id"));
        var repository = repository(new RepositoryBehavior() {
            @Override
            public Message saveAndFlush(Message message) {
                throw duplicate;
            }
        });

        DuplicateMessageIdException thrown = assertThrows(
                DuplicateMessageIdException.class,
                () -> service(repository, new SimpleMeterRegistry()).createMessage("duplicate-id"));
        assertSame(duplicate, thrown.getCause());
    }

    @Test
    void propagatesOtherIntegrityViolationsUnchanged() {
        var failure = new DataIntegrityViolationException(
                "other unique constraint",
                new ConstraintViolationException("duplicate", null, "uk_users_account_id"));
        var repository = repository(new RepositoryBehavior() {
            @Override
            public Message saveAndFlush(Message message) {
                throw failure;
            }
        });

        assertSame(failure, assertThrows(
                DataIntegrityViolationException.class,
                () -> service(repository, new SimpleMeterRegistry()).createMessage("message-3")));
    }

    @Test
    void scheduledCleanupUsesTheSameRetentionWindow() {
        var earliest = LocalDateTime.now().minusDays(31);
        var observed = new AtomicReference<LocalDateTime>();
        var repository = repository(new RepositoryBehavior() {
            @Override
            public int deleteCreatedBefore(LocalDateTime cutoff) {
                observed.set(cutoff);
                return 0;
            }
        });
        service(repository, new SimpleMeterRegistry()).cleanupExpiredMessages();
        assertNotNull(observed.get());
        assertTrue(!observed.get().isBefore(earliest) && !observed.get().isAfter(LocalDateTime.now().minusDays(31)));
    }

    @Test
    void deletesUsingRetentionCutoffAndReturnsDeletedCount() {
        var beforeCall = LocalDateTime.now().minusDays(31);
        var observedCutoff = new AtomicReference<LocalDateTime>();
        var repository = repository(new RepositoryBehavior() {
            @Override
            public int deleteCreatedBefore(LocalDateTime cutoff) {
                observedCutoff.set(cutoff);
                return 3;
            }
        });

        int deleted = service(repository, new SimpleMeterRegistry()).deleteMessagesOlderThanRetention();

        assertEquals(3, deleted);
        assertNotNull(observedCutoff.get());
        assertTrue(observedCutoff.get().isAfter(beforeCall.minusSeconds(2)));
        assertTrue(observedCutoff.get().isBefore(LocalDateTime.now().minusDays(31).plusSeconds(2)));
    }

    private static MessageService service(MessageRepository repository, SimpleMeterRegistry registry) {
        return new MessageService(
                repository,
                registry,
                new LimitedDatabaseExecutor(registry, 1, java.time.Duration.ofSeconds(1), 0));
    }

    private static MessageRepository repository(RepositoryBehavior behavior) {
        return (MessageRepository) Proxy.newProxyInstance(
                MessageRepository.class.getClassLoader(),
                new Class<?>[] { MessageRepository.class },
                (proxy, method, args) -> switch (method.getName()) {
                    case "findByMessageId" -> behavior.findByMessageId((String) args[0]);
                    case "saveAndFlush" -> behavior.saveAndFlush((Message) args[0]);
                    case "deleteCreatedBefore" -> behavior.deleteCreatedBefore((LocalDateTime) args[0]);
                    case "toString" -> "MessageRepositoryStub";
                    case "hashCode" -> System.identityHashCode(proxy);
                    case "equals" -> proxy == args[0];
                    default -> throw new UnsupportedOperationException("Unexpected repository call: " + method.getName());
                });
    }

    private abstract static class RepositoryBehavior {
        Optional<Message> findByMessageId(String messageId) {
            throw new UnsupportedOperationException();
        }

        Message saveAndFlush(Message message) {
            throw new UnsupportedOperationException();
        }

        int deleteCreatedBefore(LocalDateTime cutoff) {
            throw new UnsupportedOperationException();
        }
    }
}
