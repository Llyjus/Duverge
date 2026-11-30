package com.duverge.userdata.unit_test.service;

import static org.junit.jupiter.api.Assertions.assertDoesNotThrow;
import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.junit.jupiter.api.Assertions.assertNull;

import org.junit.jupiter.api.Test;

import com.duverge.userdata.error.DuplicateMessageIdException;
import com.duverge.userdata.error.MessageIdStateException;
import com.duverge.userdata.internal.infra.redis.RedisService;
import com.duverge.userdata.service.IdempotencyService;

class IdempotencyServiceTests {

    @Test
    void atomicallyClaimsAnUncompletedMessageIdForProcessing() {
        StubRedisService redisService = new StubRedisService(RedisService.MESSAGE_ID_UNCOMPLETED);
        IdempotencyService idempotencyService = new IdempotencyService(redisService);

        assertDoesNotThrow(() -> idempotencyService.ensureNewMessageId("new-id"));
        assertEquals("new-id", redisService.lastClaimId);
        assertEquals(RedisService.MESSAGE_ID_PROCESSING, redisService.status);
    }

    @Test
    void rejectsACompletedMessageIdAsAlreadyProcessed() {
        StubRedisService redisService = new StubRedisService(RedisService.MESSAGE_ID_COMPLETED);
        IdempotencyService idempotencyService = new IdempotencyService(redisService);

        assertThrows(DuplicateMessageIdException.class,
                () -> idempotencyService.ensureNewMessageId("completed-id"));
        assertEquals("completed-id", redisService.lastClaimId);
    }

    @Test
    void rejectsProcessingMissingOrUnknownRedisStates() {
        StubRedisService processingRedis = new StubRedisService(RedisService.MESSAGE_ID_PROCESSING);
        assertThrows(com.duverge.userdata.error.MessageIdProcessingException.class,
                () -> new IdempotencyService(processingRedis).ensureNewMessageId("busy-id"));

        StubRedisService redisService = new StubRedisService(null);
        IdempotencyService idempotencyService = new IdempotencyService(redisService);

        assertThrows(MessageIdStateException.class,
                () -> idempotencyService.ensureNewMessageId("missing-id"));
        assertThrows(MessageIdStateException.class,
                () -> new IdempotencyService(new StubRedisService("unexpected"))
                        .ensureNewMessageId("unknown-state-id"));
    }

    @Test
    void rejectsBlankMessageIdWithoutClaimingInRedis() {
        StubRedisService redisService = new StubRedisService(RedisService.MESSAGE_ID_UNCOMPLETED);

        assertThrows(MessageIdStateException.class,
                () -> new IdempotencyService(redisService).ensureNewMessageId(" "));
        assertNull(redisService.lastClaimId);
    }

    private static final class StubRedisService extends RedisService {
        private String status;
        private String lastClaimId;

        private StubRedisService(String status) {
            super(null);
            this.status = status;
        }

        @Override
        public String getMessageStatus(String messageId) {
            lastClaimId = messageId;
            return status;
        }

        @Override
        public String claimMessageId(String messageId) {
            lastClaimId = messageId;
            if (RedisService.MESSAGE_ID_UNCOMPLETED.equals(status)) {
                status = RedisService.MESSAGE_ID_PROCESSING;
                return RedisService.MESSAGE_ID_CLAIMED + ":owner-token";
            }
            return status;
        }

        @Override
        public boolean renewMessageIdLease(String messageId, String ownerToken) {
            return RedisService.MESSAGE_ID_PROCESSING.equals(status) && "owner-token".equals(ownerToken);
        }

        @Override
        public boolean releaseMessageIdClaim(String messageId, String ownerToken) {
            if (!RedisService.MESSAGE_ID_PROCESSING.equals(status)) {
                return false;
            }
            status = RedisService.MESSAGE_ID_UNCOMPLETED;
            return true;
        }
    }
}
