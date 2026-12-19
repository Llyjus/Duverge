package com.duverge.userdata.integration_test.service;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertNotEquals;
import static org.junit.jupiter.api.Assertions.assertThrows;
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

import com.duverge.userdata.service.FriendService;

@DataJpaTest(properties = "spring.jpa.hibernate.ddl-auto=create-drop")
@Import({FriendService.class, PlayerProgressServiceTests.TestBeans.class})
@Transactional(propagation = Propagation.NOT_SUPPORTED)
class FriendServiceTests {
    private static final String A = "100000000001";
    private static final String B = "100000000002";
    private static final String C = "100000000003";
    private static final String UNKNOWN = "100000000099";
    @Autowired private JdbcTemplate jdbc;
    @Autowired private FriendService friends;

    @BeforeEach
    void prepare() {
        jdbc.update("DELETE FROM friendship");
        jdbc.update("DELETE FROM users");
        jdbc.update("""
                INSERT INTO users (account_id, password, player_id) VALUES
                ('carol','c',?), ('alice','a',?), ('bob','b',?)
                """, C, A, B);
    }

    @Test
    void recipientControlsPendingRequestAndEitherFriendCanRemove() {
        friends.change(A, C, "apply");
        assertEquals(List.of(C), friends.list(A, "outgoing", 0, 20));
        assertEquals(List.of(A), friends.list(C, "incoming", 0, 20));
        assertTrue(friends.list(A, "friends", 0, 20).isEmpty());
        for (String action : List.of("apply", "accept", "reject", "remove")) {
            assertThrows(IllegalStateException.class, () -> friends.change(A, C, action));
        }
        assertThrows(IllegalStateException.class, () -> friends.change(C, A, "apply"));
        friends.change(C, A, "reject");
        assertTrue(friends.list(A, "outgoing", 0, 20).isEmpty());
        friends.change(C, A, "apply");
        friends.change(A, C, "accept");
        assertTrue(friends.list(A, "incoming", 0, 20).isEmpty());
        assertTrue(friends.list(C, "outgoing", 0, 20).isEmpty());
        assertEquals(List.of(A), friends.list(C, "friends", 0, 20));
        assertThrows(IllegalStateException.class, () -> friends.change(A, C, "accept"));
        assertThrows(IllegalStateException.class, () -> friends.change(A, C, "apply"));
        friends.change(A, B, "apply");
        friends.change(B, A, "accept");
        assertEquals(List.of(B), friends.list(A, "friends", 0, 1));
        assertEquals(List.of(C), friends.list(A, "friends", 1, 1));
        friends.change(A, C, "remove");
        friends.change(A, B, "remove");
        assertTrue(friends.list(B, "friends", 0, 20).isEmpty());
        assertThrows(IllegalStateException.class, () -> friends.change(A, B, "remove"));
    }

    @Test
    void invalidOrUnknownPlayersCannotCreateRelationships() {
        for (String id : List.of("alice", UNKNOWN, A)) {
            assertThrows(IllegalArgumentException.class, () -> friends.change(A, id, "apply"));
        }
        assertThrows(IllegalArgumentException.class, () -> friends.change(UNKNOWN, B, "apply"));
        assertThrows(IllegalArgumentException.class, () -> friends.change(A, B, "unknown"));
        assertThrows(IllegalArgumentException.class, () -> friends.list(UNKNOWN, "friends", 0, 1));
        assertThrows(IllegalArgumentException.class, () -> friends.list(A, "unknown", 0, 1));
        assertThrows(IllegalArgumentException.class, () -> friends.list(A, "incoming", -1, 1));
        assertEquals(0, jdbc.queryForObject("SELECT COUNT(*) FROM friendship", Integer.class));
    }

    @Test
    void crossedRequestsLeaveOnePendingUntilRecipientAccepts() throws Exception {
        var gate = new CyclicBarrier(2);
        try (var pool = Executors.newFixedThreadPool(2)) {
            var forward = pool.submit(() -> tryApply(gate, A, B));
            var reverse = pool.submit(() -> tryApply(gate, B, A));
            boolean fromA = forward.get(10, TimeUnit.SECONDS);
            assertNotEquals(fromA, reverse.get(10, TimeUnit.SECONDS));
            assertEquals(1, jdbc.queryForObject("SELECT COUNT(*) FROM friendship", Integer.class));
            assertTrue(friends.list(A, "friends", 0, 20).isEmpty());
            friends.change(fromA ? B : A, fromA ? A : B, "accept");
            assertEquals(List.of(B), friends.list(A, "friends", 0, 20));
        }
    }

    private boolean tryApply(CyclicBarrier gate, String actor, String target) throws Exception {
        gate.await(5, TimeUnit.SECONDS);
        try {
            friends.change(actor, target, "apply");
            return true;
        } catch (IllegalStateException conflict) {
            return false;
        }
    }
}
