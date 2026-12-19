package com.duverge.userdata.integration_test.service;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;

import java.util.List;
import java.util.concurrent.CyclicBarrier;
import java.util.concurrent.Executors;
import java.util.concurrent.TimeUnit;

import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.boot.data.jpa.test.autoconfigure.DataJpaTest;
import org.springframework.context.annotation.Import;
import org.springframework.jdbc.core.JdbcTemplate;
import org.springframework.transaction.annotation.Propagation;
import org.springframework.transaction.annotation.Transactional;

import com.duverge.userdata.service.MatchResultService;
import com.duverge.userdata.service.MatchResultService.Participant;
import com.duverge.userdata.service.ProgressAdjustment;
import com.duverge.userdata.service.ProgressRules;
import com.duverge.userdata.service.ProgressRules.Award;
import com.duverge.userdata.service.ProgressSettlementService;

@DataJpaTest(properties = {"spring.jpa.hibernate.ddl-auto=create-drop", "userdata.progress.level-experience=100,200",
        "userdata.progress.poll-ms=600000"})
@Import({MatchResultService.class, ProgressRules.class, ProgressSettlementService.class,
        PlayerProgressServiceTests.TestBeans.class, ProgressSettlementTests.Bonus.class})
@Transactional(propagation = Propagation.NOT_SUPPORTED)
class ProgressSettlementTests {
    public static class Bonus implements ProgressAdjustment {
        public Award adjust(Context context, Award current) {
            if ("bonus".equals(context.completionId()) && context.rank() == 1) {
                return new Award(current.experience(), current.rankedPoints() + 5, 0, 0);
            }
            return current;
        }
    }

    @Autowired private JdbcTemplate jdbc;
    @Autowired private MatchResultService results;
    @Autowired private ProgressSettlementService settlement;

    @BeforeEach
    void prepare() {
        for (String table : List.of("progress_entry", "match_participant", "match_result", "player_progress", "users")) {
            jdbc.update("DELETE FROM " + table);
        }
        for (String account : List.of("a", "b", "c", "d")) {
            jdbc.update("INSERT INTO users (account_id, password) VALUES (?, 'test')", account);
        }
        jdbc.update("""
                INSERT INTO player_progress (user_id, player_level, experience, ranked_points,
                    solo_league_points, duo_league_points) SELECT id, 1, 0, 100, 100, 100 FROM users
                """);
    }

    private long record(String id, String kind, String mode) {
        boolean duo = "duo".equals(mode);
        results.record(id, id, "room", kind, mode, 123, 1, "{\"duration_ms\":2099999}", List.of(
                new Participant("a", 1, 1), new Participant("b", duo ? 1 : 2, duo ? 1 : 2),
                new Participant("c", duo ? 2 : 3, duo ? 2 : 3), new Participant("d", duo ? 2 : 4, duo ? 2 : 4)));
        return jdbc.queryForObject("SELECT id FROM match_result WHERE completion_id=?", Long.class, id);
    }

    private List<Integer> values(String column) {
        return jdbc.queryForList("SELECT " + column + " FROM player_progress ORDER BY user_id", Integer.class);
    }

    @Test
    void concurrentReplayAwardsOneLedgerEntryPerPlayer() throws Exception {
        long id = record("ranked", "ranked", "solo");
        var gate = new CyclicBarrier(2);
        try (var pool = Executors.newFixedThreadPool(2)) {
            var task = (java.util.concurrent.Callable<Boolean>) () -> {
                gate.await(5, TimeUnit.SECONDS);
                return settlement.settle(id);
            };
            var one = pool.submit(task);
            var two = pool.submit(task);
            assertTrue(one.get(10, TimeUnit.SECONDS) ^ two.get(10, TimeUnit.SECONDS));
        }
        assertFalse(settlement.settle(id));
        assertEquals(List.of(120, 110, 90, 80), values("ranked_points"));
        assertEquals(List.of(2, 1, 1, 1), values("player_level"));
        assertEquals(List.of(2, 68, 34, 34), values("experience"));
        assertEquals(4, jdbc.queryForObject("SELECT COUNT(*) FROM progress_entry", Integer.class));
    }

    @Test
    void processesBacklogWithIndependentPoolsAndOptionalAdjustment() {
        record("bonus", "ranked", "solo");
        record("duo", "league", "duo");
        record("solo", "league", "solo");
        record("normal", "match", "solo");
        record("custom", "custom", "solo");
        settlement.processPending();
        settlement.processPending();
        assertEquals(List.of(125, 110, 90, 80), values("ranked_points"));
        assertEquals(List.of(120, 110, 90, 80), values("solo_league_points"));
        assertEquals(List.of(120, 120, 80, 80), values("duo_league_points"));
    }

    @Test
    void firstMatchCanCreateProgressWithoutPriorLobbyVisit() {
        jdbc.update("DELETE FROM player_progress");
        assertTrue(settlement.settle(record("first", "ranked", "duo")));
        assertEquals(List.of(20, 20, 0, 0), values("ranked_points"));
        assertEquals(List.of(2, 2, 34, 34), values("experience"));
        assertEquals(4, jdbc.queryForObject("SELECT COUNT(*) FROM progress_entry", Integer.class));
    }

    @Test
    void missingParticipantRollsBackAllChanges() {
        long id = record("pending", "ranked", "solo");
        jdbc.update("DELETE FROM player_progress WHERE user_id=(SELECT id FROM users WHERE account_id='d')");
        jdbc.update("DELETE FROM users WHERE account_id='d'");
        assertFalse(settlement.settle(id));
        assertEquals(0, jdbc.queryForObject("SELECT COUNT(*) FROM progress_entry", Integer.class));
        assertEquals(List.of(100, 100, 100), values("ranked_points"));
    }
}
