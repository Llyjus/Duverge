package com.duverge.userdata.integration_test.service;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertTrue;

import java.time.Duration;
import java.util.ArrayList;
import java.util.concurrent.CyclicBarrier;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import java.util.concurrent.Future;
import java.util.concurrent.TimeUnit;

import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.boot.data.jpa.test.autoconfigure.DataJpaTest;
import org.springframework.boot.test.context.TestConfiguration;
import org.springframework.context.annotation.Bean;
import org.springframework.context.annotation.Import;
import org.springframework.jdbc.core.JdbcTemplate;
import org.springframework.transaction.annotation.Propagation;
import org.springframework.transaction.annotation.Transactional;

import com.duverge.userdata.entity.PlayerProgress;
import com.duverge.userdata.internal.infra.LimitedDatabaseExecutor;
import com.duverge.userdata.service.PlayerProgressService;

import io.micrometer.core.instrument.simple.SimpleMeterRegistry;

@DataJpaTest(properties = "spring.jpa.hibernate.ddl-auto=create-drop")
@Import({PlayerProgressService.class, PlayerProgressServiceTests.TestBeans.class})
@Transactional(propagation = Propagation.NOT_SUPPORTED)
class PlayerProgressServiceTests {
    private static final String PLAYER = "100000000001";
    private static final String OTHER = "100000000002";

    @TestConfiguration(proxyBeanMethods = false)
    static class TestBeans {
        @Bean
        LimitedDatabaseExecutor database() {
            return new LimitedDatabaseExecutor(new SimpleMeterRegistry(), 4, Duration.ofSeconds(1), 4);
        }
    }

    @Autowired private JdbcTemplate jdbc;
    @Autowired private PlayerProgressService service;

    @BeforeEach
    void prepareAccounts() {
        jdbc.update("DELETE FROM player_progress");
        jdbc.update("DELETE FROM users");
        jdbc.update("INSERT INTO users (account_id, password, player_id) VALUES (?, ?, ?)", "alice", "a", PLAYER);
        jdbc.update("INSERT INTO users (account_id, password, player_id) VALUES (?, ?, ?)", "bob", "b", OTHER);
    }

    @Test
    void invalidUnknownAndPrivateIdsDoNotCreateProgress() {
        assertTrue(service.findByPlayerId(null).isEmpty());
        assertTrue(service.findByPlayerId("alice").isEmpty());
        assertTrue(service.findByPlayerId("100000000099").isEmpty());
        assertEquals(0, jdbc.queryForObject("SELECT COUNT(*) FROM player_progress", Integer.class));
    }

    @Test
    void storedProgressIsReturnedWithoutOverwritingOrMixingAccounts() {
        jdbc.update("""
                INSERT INTO player_progress (user_id, player_level, experience, ranked_points,
                    solo_league_points, duo_league_points)
                SELECT id, 7, 85, 3000, 123, 456 FROM users WHERE player_id = ?
                """, PLAYER);
        assertDefaults(service.findByPlayerId(OTHER).orElseThrow());
        var result = service.findByPlayerId(PLAYER).orElseThrow();
        assertEquals(7, result.getLevel());
        assertEquals(85, result.getExperience());
        assertEquals(3000, result.getRankedPoints());
        assertEquals(123, result.getSoloLeaguePoints());
        assertEquals(456, result.getDuoLeaguePoints());
        assertEquals(2, jdbc.queryForObject("SELECT COUNT(*) FROM player_progress", Integer.class));
    }

    @Test
    void concurrentFirstReadsPersistOneDefaultRowForTheCorrectAccount() throws Exception {
        int readers = 4;
        var start = new CyclicBarrier(readers);
        try (ExecutorService pool = Executors.newFixedThreadPool(readers)) {
            var results = new ArrayList<Future<PlayerProgress>>();
            for (int i = 0; i < readers; i++) {
                results.add(pool.submit(() -> {
                    start.await(5, TimeUnit.SECONDS);
                    return service.findByPlayerId(PLAYER).orElseThrow();
                }));
            }
            for (var result : results) {
                assertDefaults(result.get(10, TimeUnit.SECONDS));
            }
        }
        assertEquals(PLAYER, jdbc.queryForObject(
                "SELECT u.player_id FROM users u JOIN player_progress p ON p.user_id = u.id", String.class));
    }

    private static void assertDefaults(PlayerProgress result) {
        assertEquals(1, result.getLevel());
        assertEquals(0, result.getExperience());
        assertEquals(0, result.getRankedPoints());
        assertEquals(0, result.getSoloLeaguePoints());
        assertEquals(0, result.getDuoLeaguePoints());
    }
}
