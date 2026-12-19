package com.duverge.userdata.integration_test.service;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.junit.jupiter.api.Assertions.assertTrue;

import java.util.ArrayList;
import java.util.List;
import java.util.Map;
import java.util.concurrent.CyclicBarrier;
import java.util.concurrent.Executors;
import java.util.concurrent.Future;
import java.util.concurrent.TimeUnit;

import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.boot.data.jpa.test.autoconfigure.DataJpaTest;
import org.springframework.context.annotation.Import;
import org.springframework.jdbc.core.JdbcTemplate;
import org.springframework.transaction.PlatformTransactionManager;
import org.springframework.transaction.annotation.Propagation;
import org.springframework.transaction.annotation.Transactional;
import org.springframework.transaction.support.TransactionTemplate;

import com.duverge.userdata.service.CosmeticService;
import com.duverge.userdata.service.CosmeticService.Unlock;

@DataJpaTest(properties = "spring.jpa.hibernate.ddl-auto=create-drop")
@Import({CosmeticService.class, PlayerProgressServiceTests.TestBeans.class})
@Transactional(propagation = Propagation.NOT_SUPPORTED)
class CosmeticServiceTests {
    private static final String A = "100000000001";
    private static final String B = "100000000002";
    @Autowired private JdbcTemplate jdbc;
    @Autowired private CosmeticService cosmetics;
    @Autowired private PlatformTransactionManager manager;

    @BeforeEach
    void prepare() {
        jdbc.update("DELETE FROM player_cosmetic");
        jdbc.update("DELETE FROM users");
        jdbc.update("INSERT INTO users (account_id, password, player_id) VALUES ('a','a',?), ('b','b',?)", A, B);
    }

    @Test
    void grantsAreScopedToPlayerAndKindAndNeverIncludeDefaults() {
        assertTrue(cosmetics.list(A).isEmpty());
        assertTrue(cosmetics.unlock(A, "portrait", 1, "event"));
        assertTrue(cosmetics.unlock(A, "frame", 1, "event"));
        assertTrue(cosmetics.list(B).isEmpty());
        assertTrue(cosmetics.unlock(B, "portrait", 1, "event"));
        assertEquals(List.of(new Unlock("frame", 1), new Unlock("portrait", 1)), cosmetics.list(A));
        assertEquals(List.of(new Unlock("portrait", 1)), cosmetics.list(B));
    }

    @Test
    void validatesCatalogBoundariesOwnersAndSources() {
        Map.of("portrait", 8, "frame", 4, "card", 5, "home", 4).forEach((kind, max) -> {
            assertThrows(IllegalArgumentException.class, () -> cosmetics.unlock(A, kind, 0, "source"));
            assertThrows(IllegalArgumentException.class, () -> cosmetics.unlock(A, kind, max + 1, "source"));
            assertTrue(cosmetics.unlock(A, kind, max, "source"));
        });
        assertThrows(IllegalArgumentException.class, () -> cosmetics.unlock(A, "unknown", 1, "source"));
        assertThrows(IllegalArgumentException.class, () -> cosmetics.unlock(A, "home", -1, "source"));
        assertThrows(IllegalArgumentException.class, () -> cosmetics.unlock(A, "home", 1, "  "));
        assertThrows(IllegalArgumentException.class, () -> cosmetics.unlock(A, "home", 1, "x".repeat(256)));
        assertThrows(IllegalArgumentException.class, () -> cosmetics.unlock("100000000099", "home", 1, "source"));
        assertThrows(IllegalArgumentException.class, () -> cosmetics.list("a"));
        assertThrows(IllegalArgumentException.class, () -> cosmetics.list("100000000099"));
        assertEquals(4, cosmetics.list(A).size());
    }

    @Test
    void concurrentGrantsPreserveTheFirstSourceAndTime() throws Exception {
        long before = System.currentTimeMillis();
        var gate = new CyclicBarrier(4);
        try (var pool = Executors.newFixedThreadPool(4)) {
            var results = new ArrayList<Future<Boolean>>();
            for (int i = 0; i < 4; i++) {
                String source = "reward-" + i;
                results.add(pool.submit(() -> {
                    gate.await(5, TimeUnit.SECONDS);
                    return cosmetics.unlock(A, "card", 3, source);
                }));
            }
            var winners = new ArrayList<String>();
            for (int i = 0; i < results.size(); i++) {
                if (results.get(i).get(10, TimeUnit.SECONDS)) {
                    winners.add("reward-" + i);
                }
            }
            assertEquals(1, winners.size());
            long after = System.currentTimeMillis();
            assertFalse(cosmetics.unlock(A, "card", 3, winners.getFirst()));
            assertFalse(cosmetics.unlock(A, "card", 3, "new-source"));
            assertEquals(winners, jdbc.queryForList("SELECT source_id FROM player_cosmetic", String.class));
            long time = jdbc.queryForObject("SELECT unlocked_at_unix_millis FROM player_cosmetic", Long.class);
            assertTrue(time >= before && time <= after);
        }
    }

    @Test
    void failedBusinessTransactionRollsBackItsGrant() {
        var transaction = new TransactionTemplate(manager);
        assertThrows(IllegalStateException.class, () -> transaction.executeWithoutResult(status -> {
            assertTrue(cosmetics.unlock(A, "home", 1, "claim"));
            throw new IllegalStateException("reward failed");
        }));
        assertTrue(cosmetics.list(A).isEmpty());
        assertTrue(cosmetics.unlock(A, "home", 1, "claim"));
    }
}
