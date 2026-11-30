package com.duverge.userdata.service;

import org.springframework.stereotype.Service;

import com.duverge.userdata.error.DuplicateMessageIdException;
import com.duverge.userdata.error.MessageIdProcessingException;
import com.duverge.userdata.error.MessageIdStateException;
import com.duverge.userdata.internal.infra.redis.RedisService;

/** Validates request Message IDs against the Gateway-managed Redis state. */
@Service
public class IdempotencyService {
    private final RedisService redisService;

    public IdempotencyService(RedisService redisService) {
        this.redisService = redisService;
    }

    public void validateMessageId(String messageId) {
        if (messageId == null || messageId.isBlank()) {
            throw new MessageIdStateException("Message ID is required");
        }
    }

    /**
     * Atomically claims an uncompleted Redis reservation before business work.
     * MySQL records completion after the business operation commits.
     */
    public String ensureNewMessageId(String messageId) {
        validateMessageId(messageId);
        String status = redisService.claimMessageId(messageId);
        String claimPrefix = RedisService.MESSAGE_ID_CLAIMED + ":";
        if (status != null && status.startsWith(claimPrefix) && status.length() > claimPrefix.length()) {
            return status.substring(claimPrefix.length());
        }
        if (RedisService.MESSAGE_ID_COMPLETED.equals(status)) {
            throw new DuplicateMessageIdException("Message ID has already been processed", null);
        }
        if (RedisService.MESSAGE_ID_PROCESSING.equals(status)) {
            throw new MessageIdProcessingException("Message ID is already being processed");
        }
        if (!RedisService.MESSAGE_ID_UNCOMPLETED.equals(status)) {
            throw new MessageIdStateException("Message ID is missing or is not uncompleted in Redis");
        }

        // A successful claim includes its owner token; reject any unexpected
        // script result conservatively.
        throw new MessageIdStateException("Message ID claim was not acquired");
    }

    public void releaseMessageIdClaim(String messageId, String ownerToken) {
        if (!redisService.releaseMessageIdClaim(messageId, ownerToken)) {
            throw new MessageIdStateException("Message ID processing claim was not released");
        }
    }

    public boolean renewMessageIdLease(String messageId, String ownerToken) {
        return redisService.renewMessageIdLease(messageId, ownerToken);
    }

    /** Updates Redis only when called after the associated database transaction commits. */
    public void markMessageCompleted(String messageId) {
        redisService.markMessageCompleted(messageId);
    }
}
