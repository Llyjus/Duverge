package com.duverge.userdata.internal.infra.redis;

import java.time.Duration;
import java.util.List;
import java.util.UUID;

import org.springframework.data.redis.core.StringRedisTemplate;
import org.springframework.data.redis.core.script.DefaultRedisScript;
import org.springframework.stereotype.Service;

@Service
public class RedisService {
    public static final String MESSAGE_ID_KEY_PREFIX = "message_id:";
    public static final String MESSAGE_ID_LEASE_KEY_PREFIX = "message_id_lease:";
    public static final String MESSAGE_ID_UNCOMPLETED = "uncompleted";
    public static final String MESSAGE_ID_PROCESSING = "processing";
    public static final String MESSAGE_ID_COMPLETED = "completed";
    public static final String MESSAGE_ID_CLAIMED = "claimed";
    public static final Duration MESSAGE_ID_TTL = Duration.ofHours(1);
    public static final Duration MESSAGE_ID_LEASE_DURATION = Duration.ofSeconds(30);

    private static final DefaultRedisScript<String> CLAIM_MESSAGE_SCRIPT = new DefaultRedisScript<>("""
            local state = redis.call('GET', KEYS[1])
            local redisTime = redis.call('TIME')
            local now = tonumber(redisTime[1]) * 1000 + math.floor(tonumber(redisTime[2]) / 1000)
            local leaseDuration = tonumber(ARGV[4])
            local leaseUntil = now + leaseDuration
            local leaseValue = ARGV[5] .. '|' .. tostring(leaseUntil)
            if state == ARGV[1] then
                redis.call('SET', KEYS[1], ARGV[2], 'KEEPTTL')
                local reservationTtl = redis.call('PTTL', KEYS[1])
                if reservationTtl > 0 then
                    redis.call('SET', KEYS[2], leaseValue, 'PX', reservationTtl)
                else
                    redis.call('SET', KEYS[2], leaseValue)
                end
                return ARGV[3] .. ':' .. ARGV[5]
            end
            if state == ARGV[2] then
                local lease = redis.call('GET', KEYS[2])
                if lease then
                    local delimiter = string.find(lease, '|')
                    local expiresAt = delimiter and tonumber(string.sub(lease, delimiter + 1))
                    if expiresAt and expiresAt <= now then
                        redis.call('SET', KEYS[2], leaseValue, 'KEEPTTL')
                        return ARGV[3] .. ':' .. ARGV[5]
                    end
                end
            end
            return state or ''
            """, String.class);

    private static final DefaultRedisScript<Long> RENEW_MESSAGE_LEASE_SCRIPT = new DefaultRedisScript<>("""
            local lease = redis.call('GET', KEYS[2])
            if redis.call('GET', KEYS[1]) ~= ARGV[1] or not lease then
                return 0
            end
            local delimiter = string.find(lease, '|')
            if not delimiter or string.sub(lease, 1, delimiter - 1) ~= ARGV[2] then
                return 0
            end
            local redisTime = redis.call('TIME')
            local now = tonumber(redisTime[1]) * 1000 + math.floor(tonumber(redisTime[2]) / 1000)
            local leaseUntil = now + tonumber(ARGV[3])
            redis.call('SET', KEYS[2], ARGV[2] .. '|' .. tostring(leaseUntil), 'KEEPTTL')
            return 1
            """, Long.class);

    private static final DefaultRedisScript<Long> RELEASE_MESSAGE_SCRIPT = new DefaultRedisScript<>("""
            local lease = redis.call('GET', KEYS[2])
            if redis.call('GET', KEYS[1]) ~= ARGV[1] or not lease then
                return 0
            end
            local delimiter = string.find(lease, '|')
            if not delimiter or string.sub(lease, 1, delimiter - 1) ~= ARGV[2] then
                return 0
            end
            redis.call('SET', KEYS[1], ARGV[3], 'KEEPTTL')
            redis.call('DEL', KEYS[2])
            return 1
            """, Long.class);

    private final StringRedisTemplate redisTemplate;

    public RedisService(StringRedisTemplate redisTemplate) {
        this.redisTemplate = redisTemplate;
    }

    /** Returns the current Redis status for a Gateway-reserved Message ID. */
    public String getMessageStatus(String messageId) {
        if (messageId == null || messageId.isBlank()) {
            return null;
        }
        return redisTemplate.opsForValue().get(MESSAGE_ID_KEY_PREFIX + messageId);
    }

    /** True only while Gateway's reservation still has the expected initial value. */
    public boolean isMessageUncompleted(String messageId) {
        return MESSAGE_ID_UNCOMPLETED.equals(getMessageStatus(messageId));
    }

    /** Atomically claims an initial reservation or takes over an expired lease. */
    public String claimMessageId(String messageId) {
        if (messageId == null || messageId.isBlank()) {
            return null;
        }
        String ownerToken = UUID.randomUUID().toString();
        return redisTemplate.execute(
                CLAIM_MESSAGE_SCRIPT,
                List.of(MESSAGE_ID_KEY_PREFIX + messageId, MESSAGE_ID_LEASE_KEY_PREFIX + messageId),
                MESSAGE_ID_UNCOMPLETED,
                MESSAGE_ID_PROCESSING,
                MESSAGE_ID_CLAIMED,
                Long.toString(MESSAGE_ID_LEASE_DURATION.toMillis()),
                ownerToken);
    }

    /** Renews an active claim only when its owner token still matches. */
    public boolean renewMessageIdLease(String messageId, String ownerToken) {
        if (messageId == null || messageId.isBlank() || ownerToken == null || ownerToken.isBlank()) {
            return false;
        }
        Long renewed = redisTemplate.execute(
                RENEW_MESSAGE_LEASE_SCRIPT,
                List.of(MESSAGE_ID_KEY_PREFIX + messageId, MESSAGE_ID_LEASE_KEY_PREFIX + messageId),
                MESSAGE_ID_PROCESSING,
                ownerToken,
                Long.toString(MESSAGE_ID_LEASE_DURATION.toMillis()));
        return Long.valueOf(1).equals(renewed);
    }

    /** Releases only this operation's processing state, preserving its TTL. */
    public boolean releaseMessageIdClaim(String messageId, String ownerToken) {
        if (messageId == null || messageId.isBlank() || ownerToken == null || ownerToken.isBlank()) {
            return false;
        }
        Long released = redisTemplate.execute(
                RELEASE_MESSAGE_SCRIPT,
                List.of(MESSAGE_ID_KEY_PREFIX + messageId, MESSAGE_ID_LEASE_KEY_PREFIX + messageId),
                MESSAGE_ID_PROCESSING,
                ownerToken,
                MESSAGE_ID_UNCOMPLETED);
        return Long.valueOf(1).equals(released);
    }

    /** Marks a Gateway-reserved Message ID complete after its database work commits. */
    public void markMessageCompleted(String messageId) {
        if (messageId == null || messageId.isBlank()) {
            throw new IllegalArgumentException("Message ID is required");
        }
        redisTemplate.opsForValue().set(
                MESSAGE_ID_KEY_PREFIX + messageId,
                MESSAGE_ID_COMPLETED,
                MESSAGE_ID_TTL);
        redisTemplate.delete(MESSAGE_ID_LEASE_KEY_PREFIX + messageId);
    }
}
