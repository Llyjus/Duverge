package com.duverge.userdata.unit_test.service;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertNull;
import static org.junit.jupiter.api.Assertions.assertTrue;
import static org.junit.jupiter.api.Assertions.assertNotNull;

import java.lang.reflect.Proxy;
import java.time.Duration;
import java.util.List;

import org.junit.jupiter.api.Test;
import org.springframework.data.redis.core.StringRedisTemplate;
import org.springframework.data.redis.core.ValueOperations;
import org.springframework.data.redis.core.script.RedisScript;

import com.duverge.userdata.internal.infra.redis.RedisService;

class RedisServiceTests {

    @Test
    void retrievesGatewayMessageStatusUsingItsRedisKeyAndChecksUncompletedState() {
        StubStringRedisTemplate redisTemplate = new StubStringRedisTemplate("uncompleted");
        RedisService redisService = new RedisService(redisTemplate);

        assertEquals("uncompleted", redisService.getMessageStatus("request-123"));
        assertEquals("message_id:request-123", redisTemplate.lastReadKey);
        assertTrue(redisService.isMessageUncompleted("request-123"));

        redisTemplate.status = "completed";
        assertFalse(redisService.isMessageUncompleted("request-123"));

        redisService.markMessageCompleted("request-123");
        assertEquals("message_id:request-123", redisTemplate.lastWrittenKey);
        assertEquals("completed", redisTemplate.status);
        assertEquals(Duration.ofHours(1), redisTemplate.lastWriteTtl);
    }

    @Test
    void doesNotQueryRedisForBlankMessageIds() {
        StubStringRedisTemplate redisTemplate = new StubStringRedisTemplate("uncompleted");
        RedisService redisService = new RedisService(redisTemplate);

        assertNull(redisService.getMessageStatus(" "));
        assertFalse(redisService.isMessageUncompleted(""));
        assertNull(redisTemplate.lastReadKey);
    }

    @Test
    void atomicallyClaimsAndReleasesMessageIdLeaseWhilePreservingInitialTtlState() {
        StubStringRedisTemplate redisTemplate = new StubStringRedisTemplate("uncompleted");
        RedisService redisService = new RedisService(redisTemplate);

        String claim = redisService.claimMessageId("request-123");
        assertTrue(claim.startsWith(RedisService.MESSAGE_ID_CLAIMED + ":"));
        assertEquals("message_id:request-123", redisTemplate.lastScriptKey);
        assertEquals("message_id_lease:request-123", redisTemplate.lastLeaseKey);
        assertNotNull(redisTemplate.lastClaimScript);
        assertTrue(redisTemplate.lastClaimScript.contains("expiresAt <= now"));
        assertTrue(redisTemplate.lastClaimScript.contains("KEEPTTL"));
        assertEquals("processing", redisTemplate.status);
        String ownerToken = claim.substring((RedisService.MESSAGE_ID_CLAIMED + ":").length());
        assertTrue(redisService.renewMessageIdLease("request-123", ownerToken));
        assertTrue(redisService.releaseMessageIdClaim("request-123", ownerToken));
        assertEquals("uncompleted", redisTemplate.status);
        assertFalse(redisService.releaseMessageIdClaim("request-123", ownerToken));
    }

    private static final class StubStringRedisTemplate extends StringRedisTemplate {
        private String status;
        private String lastReadKey;
        private String lastWrittenKey;
        private String lastScriptKey;
        private String lastLeaseKey;
        private String lastClaimScript;
        private String lastDeletedKey;
        private Duration lastWriteTtl;

        private StubStringRedisTemplate(String status) {
            this.status = status;
        }

        @Override
        @SuppressWarnings("unchecked")
        public <T> T execute(RedisScript<T> script, List<String> keys, Object... args) {
            lastScriptKey = keys.get(0);
            if (keys.size() > 1) {
                lastLeaseKey = keys.get(1);
            }
            if (args.length == 5) {
                lastClaimScript = script.getScriptAsString();
                if (args[0].equals(status)) {
                    status = (String) args[1];
                    return (T) (args[2] + ":" + args[4]);
                }
                return (T) status;
            }
            if (args.length == 3 && script.getScriptAsString().contains("DEL")) {
                if (!args[0].equals(status)) {
                    return (T) Long.valueOf(0);
                }
                status = (String) args[2];
                return (T) Long.valueOf(1);
            }
            if (args.length == 3) {
                return (T) Long.valueOf(1);
            }
            return null;
        }

        @Override
        @SuppressWarnings("unchecked")
        public ValueOperations<String, String> opsForValue() {
            return (ValueOperations<String, String>) Proxy.newProxyInstance(
                    ValueOperations.class.getClassLoader(),
                    new Class<?>[] { ValueOperations.class },
                    (proxy, method, args) -> {
                        if (method.getName().equals("get")) {
                            lastReadKey = (String) args[0];
                            return status;
                        }
                        if (method.getName().equals("set")) {
                            lastWrittenKey = (String) args[0];
                            status = (String) args[1];
                            if (args.length == 3) {
                                lastWriteTtl = (Duration) args[2];
                            }
                            return null;
                        }
                        if (method.getName().equals("toString")) {
                            return "StubValueOperations";
                        }
                        return null;
                    });
        }

        @Override
        public Boolean delete(String key) {
            lastDeletedKey = key;
            return true;
        }
    }
}
