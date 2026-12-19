package com.duverge.userdata.integration_test.service;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.junit.jupiter.api.Assertions.assertTrue;

import java.util.ArrayList;
import java.util.Comparator;
import java.util.List;
import java.util.UUID;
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
import org.springframework.transaction.annotation.Propagation;
import org.springframework.transaction.annotation.Transactional;

import com.duverge.userdata.service.MessageService;
import com.duverge.userdata.service.PrivateChatService;
import com.duverge.userdata.service.PrivateChatService.Conversation;
import com.duverge.userdata.service.PrivateChatService.Message;

@DataJpaTest(properties = "spring.jpa.hibernate.ddl-auto=create-drop")
@Import({PrivateChatService.class, MessageService.class, UserRegistrationTransactionTests.TestBeans.class})
@Transactional(propagation = Propagation.NOT_SUPPORTED)
class PrivateChatServiceTests {
    private static final String A = "100000000001";
    private static final String B = "100000000002";
    private static final String C = "100000000003";
    private static final String UNKNOWN = "100000000099";
    @Autowired private JdbcTemplate jdbc;
    @Autowired private PrivateChatService chat;
    @Autowired private MessageService receipts;

    @BeforeEach
    void prepare() {
        jdbc.update("DELETE FROM private_chat");
        jdbc.update("DELETE FROM users");
        jdbc.update("""
                INSERT INTO users (account_id, password, player_id) VALUES
                ('alice','a',?), ('bob','b',?), ('carol','c',?)
                """, A, B, C);
    }

    private String id() {
        return UUID.randomUUID().toString();
    }

    @Test
    void historyUsesAnExclusiveCursorAndNeverExposesUnrelatedPairs() {
        var first = chat.save(id(), A, B, "text", "你好", 300);
        var other = chat.save(id(), B, C, "text", "private", 200);
        var second = chat.save(id(), C, A, "emoji", "🌙", 100);
        var third = chat.save(id(), B, A, "room_invite", "Duverge:room:1:custom:12345", 100);
        assertEquals(List.of(first, second), chat.history(A, "", 0, 2));
        assertEquals(List.of(third), chat.history(A, "", second.cursor(), 101));
        assertEquals(List.of(first, third), chat.history(A, B, 0, 101));
        assertEquals(List.of(first, third), chat.history(B, A, 0, 101));
        assertEquals(List.of(other, second), chat.history(C, "", 0, 101));
        assertTrue(chat.history(A, "", third.cursor(), 1).isEmpty());
    }

    @Test
    void readReceiptsAreDirectionalAndHistorySurvivesScheduledCleanup() {
        var first = chat.save(id(), B, A, "text", "old", 1);
        chat.save(id(), A, B, "text", "outgoing", 2);
        chat.save(id(), C, A, "text", "different peer", 3);
        chat.save(id(), B, A, "text", "later", 4);
        assertEquals(1, chat.markRead(A, B, first.cursor()));
        assertEquals(0, chat.markRead(A, B, first.cursor()));
        assertEquals(List.of(true, false, false, false), chat.history(A, "", 0, 101)
                .stream().map(Message::read).toList());
        assertTrue(chat.save(first.messageId(), B, A, "text", "old", 1).read());
        assertEquals(1, chat.markRead(A, B, Long.MAX_VALUE));
        jdbc.update("INSERT INTO messages (message_id, created_at) VALUES (?, ?)", first.messageId(),
                java.time.LocalDateTime.now().minusDays(365));
        receipts.cleanupExpiredMessages();
        assertTrue(receipts.findByMessageId(first.messageId()).isEmpty());
        assertEquals(4, chat.history(A, "", 0, 101).size());
    }

    @Test
    void validatesBothPlayersChannelContentBytesAndPageBounds() {
        String full = "🌙".repeat(2048);
        var saved = chat.save(id(), A, B, "text", full, 1);
        assertEquals(full, saved.content());
        assertThrows(IllegalArgumentException.class, () -> chat.save(id(), A, B, "text", full + "x", 1));
        assertThrows(IllegalArgumentException.class, () -> chat.save(id(), A, B, "room", "x", 1));
        assertThrows(IllegalArgumentException.class, () -> chat.save("bad", A, B, "text", "x", 1));
        assertThrows(IllegalArgumentException.class, () -> chat.save(id(), A, A, "text", "x", 1));
        assertThrows(IllegalArgumentException.class, () -> chat.save(id(), UNKNOWN, A, "text", "x", 1));
        assertThrows(IllegalArgumentException.class, () -> chat.save(id(), A, UNKNOWN, "text", "x", 1));
        assertThrows(IllegalArgumentException.class, () -> chat.history("alice", B, 0, 1));
        assertThrows(IllegalArgumentException.class, () -> chat.history(A, "", -1, 1));
        assertThrows(IllegalArgumentException.class, () -> chat.history(A, "", 0, 0));
        assertThrows(IllegalArgumentException.class, () -> chat.history(A, "", 0, 102));
        assertThrows(IllegalArgumentException.class, () -> chat.markRead(A, "", 1));
        assertThrows(IllegalArgumentException.class, () -> chat.markRead(A, B, -1));
        assertThrows(IllegalStateException.class, () -> chat.save(saved.messageId(), A, C, "text", full, 1));
        assertThrows(IllegalStateException.class, () -> chat.save(saved.messageId(), A, B, "text", "changed", 1));
        assertEquals(List.of(saved), chat.history(A, "", 0, 101));
    }

    @Test
    void concurrentRetriesAndCrossedSendsProduceOneCursorPerMessage() throws Exception {
        var gate = new CyclicBarrier(4);
        String shared = id();
        try (var pool = Executors.newFixedThreadPool(4)) {
            var results = new ArrayList<Future<Message>>();
            for (int i = 0; i < 4; i++) {
                int n = i;
                results.add(pool.submit(() -> {
                    gate.await(5, TimeUnit.SECONDS);
                    return switch (n) {
                        case 0, 1 -> chat.save(shared, A, B, "text", "same", 1);
                        case 2 -> chat.save(id(), B, A, "text", "reply", 2);
                        default -> chat.save(id(), A, C, "text", "other", 3);
                    };
                }));
            }
            var saved = new ArrayList<Message>();
            for (var result : results) {
                saved.add(result.get(10, TimeUnit.SECONDS));
            }
            assertEquals(saved.getFirst(), saved.get(1));
            var expected = saved.stream().distinct().sorted(Comparator.comparingLong(Message::cursor)).toList();
            assertEquals(3, expected.size());
            assertEquals(expected, chat.history(A, "", 0, 101));
            assertEquals(expected.subList(1, 3), chat.history(A, "", expected.getFirst().cursor(), 2));
        }
    }

    @Test
    void conversationsPageAfterGroupingAndCountOnlyIncomingUnreadMessages() {
        assertTrue(chat.conversations(A, 0, 101).items().isEmpty());
        var first = chat.save(id(), B, A, "text", "one", 900);
        chat.save(id(), B, A, "text", "two", 800);
        var fromC = chat.save(id(), C, A, "text", "third", 700);
        var outgoing = chat.save(id(), A, B, "emoji", "🌙", 600);
        var unrelated = chat.save(id(), B, C, "text", "private", 500);
        var latest = new Conversation(B, outgoing, 2);
        var older = new Conversation(C, fromC, 1);
        assertEquals(List.of(latest, older), chat.conversations(A, 0, 101).items());
        var firstPage = chat.conversations(A, 0, 1);
        assertEquals(List.of(latest), firstPage.items());
        assertEquals(3, firstPage.totalUnreadCount());
        assertEquals(3, chat.conversations(A, fromC.cursor(), 101).totalUnreadCount());
        assertEquals(List.of(older), chat.conversations(A, outgoing.cursor(), 101).items());
        assertTrue(chat.conversations(A, fromC.cursor(), 101).items().isEmpty());
        assertEquals(List.of(new Conversation(C, unrelated, 0), new Conversation(A, outgoing, 1)),
                chat.conversations(B, 0, 101).items());
        assertEquals(1, chat.markRead(A, B, first.cursor()));
        assertEquals(new Conversation(B, outgoing, 1), chat.conversations(A, 0, 1).items().getFirst());
        assertEquals(1, chat.markRead(A, C, fromC.cursor()));
        var read = chat.conversations(A, outgoing.cursor(), 1).items().getFirst();
        assertTrue(read.latest().read());
        assertEquals(0, read.unreadCount());
        assertEquals(1, chat.conversations(A, 0, 1).totalUnreadCount());
        assertEquals(1, chat.conversations(B, unrelated.cursor(), 1).items().getFirst().unreadCount());
    }

    @Test
    void olderPagesBothDirectionsWithAnExclusiveCursorAndRequiredPeer() {
        var first = chat.save(id(), A, B, "text", "first", 3);
        chat.save(id(), A, C, "text", "another peer", 4);
        var second = chat.save(id(), B, A, "text", "second", 2);
        chat.save(id(), C, B, "text", "another conversation", 5);
        var last = chat.save(id(), A, B, "text", "last", 1);
        assertEquals(List.of(last, second), chat.older(A, B, 0, 2));
        assertEquals(List.of(first), chat.older(A, B, second.cursor(), 101));
        assertEquals(List.of(second, first), chat.older(B, A, last.cursor(), 101));
        assertTrue(chat.older(A, B, first.cursor(), 1).isEmpty());
        chat.markRead(A, B, second.cursor());
        assertTrue(chat.older(B, A, last.cursor(), 1).getFirst().read());
        assertThrows(IllegalArgumentException.class, () -> chat.older(A, "", 0, 1));
        assertThrows(IllegalArgumentException.class, () -> chat.older(A, A, 0, 1));
        assertThrows(IllegalArgumentException.class, () -> chat.older(A, UNKNOWN, 0, 1));
        assertThrows(IllegalArgumentException.class, () -> chat.older(A, B, -1, 1));
        assertThrows(IllegalArgumentException.class, () -> chat.older(A, B, 0, 102));
        assertThrows(IllegalArgumentException.class, () -> chat.conversations(UNKNOWN, 0, 1));
        assertThrows(IllegalArgumentException.class, () -> chat.conversations(A, -1, 1).items());
        assertThrows(IllegalArgumentException.class, () -> chat.conversations(A, 0, 0));
    }
}
