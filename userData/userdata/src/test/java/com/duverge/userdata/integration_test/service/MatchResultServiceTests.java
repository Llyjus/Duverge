package com.duverge.userdata.integration_test.service;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertThrows;

import java.util.List;
import java.util.concurrent.CyclicBarrier;
import java.util.concurrent.Executors;
import java.util.concurrent.TimeUnit;

import org.junit.jupiter.api.Test;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.boot.data.jpa.test.autoconfigure.DataJpaTest;
import org.springframework.context.annotation.Import;
import org.springframework.jdbc.core.JdbcTemplate;
import org.springframework.transaction.annotation.Propagation;
import org.springframework.transaction.annotation.Transactional;

import com.duverge.userdata.service.MatchResultService;
import com.duverge.userdata.service.MatchResultService.ConflictException;
import com.duverge.userdata.service.MatchResultService.Participant;

@DataJpaTest(properties = "spring.jpa.hibernate.ddl-auto=create-drop")
@Import({MatchResultService.class, PlayerProgressServiceTests.TestBeans.class})
@Transactional(propagation = Propagation.NOT_SUPPORTED)
class MatchResultServiceTests {
    @Autowired private JdbcTemplate jdbc;
    @Autowired private MatchResultService service;

    private static final String RAW = "{ \"note\":\"胜利\" }";
    private static final List<Participant> PLAYERS = List.of(
            new Participant("alice", 1, 2), new Participant("bob", 2, 1));

    private void save(String completion, String instance, String json) {
        service.record(completion, instance, "room", "ranked", "solo", 123, 2, json, PLAYERS);
    }

    @Test
    void concurrentReplayAndConflictsPreserveOriginal() throws Exception {
        var start = new CyclicBarrier(2);
        try (var pool = Executors.newFixedThreadPool(2)) {
            var task = (java.util.concurrent.Callable<Void>) () -> {
                start.await(5, TimeUnit.SECONDS);
                save("c", "i", RAW);
                return null;
            };
            var first = pool.submit(task);
            var second = pool.submit(task);
            first.get(10, TimeUnit.SECONDS);
            second.get(10, TimeUnit.SECONDS);
        }
        save("c", "i", RAW);
        assertThrows(ConflictException.class, () -> save("other", "i", RAW));
        assertThrows(ConflictException.class, () -> save("c", "other", RAW));
        assertThrows(ConflictException.class, () -> save("c", "i", "{}"));
        assertEquals(RAW, jdbc.queryForObject("SELECT settlement_json FROM match_result WHERE completion_id='c'", String.class));
        assertEquals(List.of("bob", "alice"), jdbc.queryForList("""
                SELECT account_id FROM match_participant p JOIN match_result r ON p.result_id=r.id
                WHERE r.completion_id='c' ORDER BY finish_rank
                """, String.class));
    }

    @Test
    void validatesModeTeamsAndSettlement() {
        assertThrows(IllegalArgumentException.class, () -> save("d", "j", "broken"));
        assertThrows(IllegalArgumentException.class, () ->
                service.record("d", "j", "r", "league", "duo", 1, 2, RAW, PLAYERS));
        assertThrows(IllegalArgumentException.class, () ->
                service.record("d", "j", "r", "league", "solo", 1, 1, RAW, PLAYERS));
        service.record("d", "j", "r", "league", "duo", 1, 2, RAW, List.of(
                PLAYERS.getFirst(), PLAYERS.getLast(), new Participant("eve", 1, 2), new Participant("dan", 2, 1)));
        assertEquals(4, jdbc.queryForObject("""
                SELECT COUNT(*) FROM match_participant p JOIN match_result r ON p.result_id=r.id
                WHERE r.completion_id='d'
                """, Integer.class));
    }
}
