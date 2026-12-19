package com.duverge.userdata.integration_test.service;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertTrue;

import java.util.List;

import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.boot.data.jpa.test.autoconfigure.DataJpaTest;
import org.springframework.context.annotation.Import;
import org.springframework.jdbc.core.JdbcTemplate;

import com.duverge.userdata.service.IdempotencyService;
import com.duverge.userdata.service.MatchHistoryService;
import com.duverge.userdata.service.MatchHistoryService.Member;
import com.duverge.userdata.service.MatchResultService;
import com.duverge.userdata.service.MatchResultService.Participant;
import com.duverge.userdata.service.MessageService;
import com.duverge.userdata.service.UserService;

@DataJpaTest(properties = "spring.jpa.hibernate.ddl-auto=create-drop")
@Import({MatchHistoryService.class, MatchResultService.class, UserService.class, MessageService.class,
        IdempotencyService.class, UserRegistrationTransactionTests.TestBeans.class})
class MatchHistoryServiceTests {
    private static final String ALICE = "100000000001";
    private static final String BOB = "100000000002";
    private static final String CAROL = "100000000003";
    @Autowired private JdbcTemplate jdbc;
    @Autowired private MatchHistoryService history;
    @Autowired private MatchResultService results;

    @BeforeEach
    void prepare() {
        jdbc.update("""
                INSERT INTO users (account_id, password, player_id) VALUES
                ('alice','a',?), ('bob','b',?), ('carol','c',?), ('legacy','d',NULL)
                """, ALICE, BOB, CAROL);
    }

    @Test
    void tiesShareRankAndSkipFollowingPositions() {
        assertEquals(0, history.rankedPosition(ALICE));
        jdbc.update("""
                INSERT INTO player_progress (user_id, player_level, experience, solo_league_points, duo_league_points, ranked_points)
                SELECT id, 1, 0, 0, 0, CASE account_id WHEN 'alice' THEN 0 WHEN 'legacy' THEN 10 ELSE 30 END FROM users
                """);
        assertEquals(0, history.rankedPosition(ALICE));
        assertEquals(1, history.rankedPosition(BOB));
        assertEquals(1, history.rankedPosition(CAROL));
        jdbc.update("UPDATE player_progress SET ranked_points=20 WHERE ranked_points=0");
        assertEquals(3, history.rankedPosition(ALICE));
        assertEquals(0, history.rankedPosition("100000000099"));
    }

    @Test
    void pagesMatchesBeforeExpandingRostersAndBackfillsLegacyPlayers() {
        match("first", 2999, "alice", "bob");
        match("last", 2999, "legacy", "alice");
        match("unrelated", 4000, "bob", "carol");
        match("older", 1000, "alice", "carol");
        var page = history.recent(ALICE, 0, 2);
        assertEquals(2, page.size());
        var latest = page.getFirst();
        assertEquals(2, latest.endedAtUnix());
        assertEquals(2, latest.rank());
        assertEquals(2, latest.teamId());
        assertEquals(1, latest.winnerTeamId());
        var id = jdbc.queryForObject("SELECT player_id FROM users WHERE account_id='legacy'", String.class);
        assertTrue(id.matches("[1-9][0-9]{11}"));
        assertEquals(List.of(new Member(id, 1, 1), new Member(ALICE, 2, 2)), latest.players());
        assertEquals(List.of(new Member(ALICE, 1, 1), new Member(BOB, 2, 2)), page.getLast().players());
        assertEquals(latest, history.recent(ALICE, 0, 1).getFirst());
        var next = history.recent(ALICE, 1, 2);
        assertEquals(page.getLast(), next.getFirst());
        assertEquals(CAROL, next.getLast().players().getLast().playerId());
        assertTrue(history.recent(ALICE, 3, 1).isEmpty());
        assertTrue(history.recent("alice", 0, 1).isEmpty());
    }

    private void match(String id, long time, String winner, String loser) {
        results.record(id, id, "room", "custom", "solo", time, 1, "{}",
                List.of(new Participant(winner, 1, 1), new Participant(loser, 2, 2)));
    }
}
