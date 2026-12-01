package com.duverge.userdata.service;

import java.util.Optional;
import java.util.function.Supplier;
import java.time.LocalDateTime;

import org.springframework.stereotype.Service;
import org.springframework.scheduling.annotation.Scheduled;
import org.springframework.transaction.annotation.Transactional;
import org.springframework.dao.DataIntegrityViolationException;

import com.duverge.userdata.entity.Message;
import com.duverge.userdata.error.DatabaseConstraintClassifier;
import com.duverge.userdata.error.DuplicateMessageIdException;
import com.duverge.userdata.internal.infra.LimitedDatabaseExecutor;
import com.duverge.userdata.repository.MessageRepository;

import io.micrometer.core.instrument.MeterRegistry;
import io.micrometer.core.instrument.Timer;

@Service
public class MessageService {

    private static final long MESSAGE_RETENTION_DAYS = 31;

    private final MessageRepository messageRepository;
    private final MeterRegistry meterRegistry;
    private final LimitedDatabaseExecutor databaseExecutor;

    public MessageService(
            MessageRepository messageRepository,
            MeterRegistry meterRegistry,
            LimitedDatabaseExecutor databaseExecutor) {
        this.messageRepository = messageRepository;
        this.meterRegistry = meterRegistry;
        this.databaseExecutor = databaseExecutor;
    }

    public Optional<Message> findByMessageId(String messageId) {
        return timedDatabase("find_by_message_id", () -> messageRepository.findByMessageId(messageId));
    }

    @Transactional
    public Message createMessage(String messageId) {
        return createMessage(messageId, null, null);
    }

    @Transactional
    public Message createMessage(String messageId, String operationType, Boolean result) {
        Message message = operationType == null
                ? new Message(messageId)
                : new Message(messageId, operationType, Boolean.TRUE.equals(result));
        try {
            // Flush here so a duplicate ID is classified at this boundary,
            // rather than leaking out later as an ambiguous commit failure.
            return timedDatabase("save", () -> messageRepository.saveAndFlush(message));
        } catch (DataIntegrityViolationException e) {
            if (DatabaseConstraintClassifier.violates(e, "uk_messages_id")) {
                throw new DuplicateMessageIdException("Message ID has already been recorded", e);
            }
            throw e;
        }
    }

    @Transactional
    public int deleteMessagesOlderThanRetention() {
        LocalDateTime cutoff = LocalDateTime.now().minusDays(MESSAGE_RETENTION_DAYS);
        return timedDatabase("delete_expired_messages", () -> messageRepository.deleteCreatedBefore(cutoff));
    }

    @Scheduled(cron = "0 0 3 * * *")
    @Transactional
    public void cleanupExpiredMessages() {
        deleteMessagesOlderThanRetention();
    }

    private <T> T timedDatabase(String operation, Supplier<T> action) {
        return databaseExecutor.execute(() -> Timer.builder("userdata.database.operation")
                .description("User database operation duration")
                .tag("operation", operation)
                .register(meterRegistry)
                .record(action));
    }
}
