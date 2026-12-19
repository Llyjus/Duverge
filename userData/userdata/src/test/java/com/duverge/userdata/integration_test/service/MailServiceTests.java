package com.duverge.userdata.integration_test.service;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertNotEquals;
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.junit.jupiter.api.Assertions.assertTrue;

import java.util.ArrayList;
import java.util.List;
import java.util.concurrent.CyclicBarrier;
import java.util.concurrent.Executors;
import java.util.concurrent.Future;
import java.util.concurrent.TimeUnit;
import java.util.stream.IntStream;

import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.boot.data.jpa.test.autoconfigure.DataJpaTest;
import org.springframework.context.annotation.Import;
import org.springframework.jdbc.core.JdbcTemplate;
import org.springframework.transaction.annotation.Propagation;
import org.springframework.transaction.annotation.Transactional;

import com.duverge.userdata.service.MailService;
import com.duverge.userdata.service.MailService.Letter;
import com.duverge.userdata.service.MailService.Claim;
import com.duverge.userdata.service.WalletService;
import com.duverge.userdata.service.WalletService.Balance;

@DataJpaTest(properties = "spring.jpa.hibernate.ddl-auto=create-drop")
@Import({MailService.class, WalletService.class, PlayerProgressServiceTests.TestBeans.class})
@Transactional(propagation = Propagation.NOT_SUPPORTED)
class MailServiceTests {
    private static final String A = "100000000001";
    private static final String B = "100000000002";
    @Autowired private JdbcTemplate jdbc;
    @Autowired private MailService mail;
    @Autowired private WalletService wallets;

    @BeforeEach
    void prepare() {
        jdbc.update("DELETE FROM player_mail");
        jdbc.update("DELETE FROM wallet_entry");
        jdbc.update("DELETE FROM wallet");
        jdbc.update("DELETE FROM users");
        jdbc.update("INSERT INTO users (account_id, password, player_id) VALUES ('a','a',?), ('b','b',?)", A, B);
    }

    private String deliver(String player, String batch, long time) {
        return mail.deliver(player, batch, "标题", "系统", time, "正文", 100, 25);
    }

    @Test
    void unreadPagesAndMarkAllAreScopedToOwner() {
        String first = deliver(A, "first", 200);
        String second = deliver(A, "second", 200);
        String older = deliver(A, "older", 100);
        String other = deliver(B, "second", 200);
        assertNotEquals(second, other);
        assertEquals(new Letter(second, "标题", "系统", 200, "正文", false, false, 100, 25),
                mail.list(A, false, 0, 1).getFirst());
        assertEquals(List.of(first, older), mail.list(A, true, 1, 2).stream().map(Letter::mailId).toList());
        assertThrows(IllegalArgumentException.class, () -> mail.markRead(A, List.of(first, other), false));
        assertEquals(3, mail.list(A, true, 0, 100).size());
        assertEquals(2, mail.markRead(A, List.of(first, second), false));
        assertEquals(0, mail.markRead(A, List.of(second), false));
        assertEquals(older, mail.list(A, true, 0, 1).getFirst().mailId());
        assertEquals(1, mail.markRead(A, List.of(), true));
        assertEquals(0, mail.markRead(A, List.of(), true));
        assertTrue(mail.list(A, true, 0, 100).isEmpty());
        assertTrue(mail.list(A, false, 0, 100).stream().allMatch(row -> row.read() && !row.claimed()));
        assertEquals(other, mail.list(B, true, 0, 1).getFirst().mailId());
        assertEquals(0, jdbc.queryForObject("SELECT COUNT(*) FROM wallet_entry", Integer.class));
    }

    @Test
    void rejectsAmbiguousSelectionsAndInvalidPages() {
        var id = deliver(A, "batch", 100);
        assertThrows(IllegalArgumentException.class, () -> mail.markRead(A, List.of(), false));
        assertThrows(IllegalArgumentException.class, () -> mail.markRead(A, List.of(id), true));
        assertThrows(IllegalArgumentException.class, () -> mail.markRead(A, List.of(id, id), false));
        var oversized = IntStream.range(0, 101).mapToObj(Integer::toString).toList();
        assertThrows(IllegalArgumentException.class, () -> mail.markRead(A, oversized, false));
        assertThrows(IllegalArgumentException.class, () -> mail.list(A, false, -1, 1));
        assertThrows(IllegalArgumentException.class, () -> mail.list(A, false, 1_000_001, 1));
        assertThrows(IllegalArgumentException.class, () -> mail.list(A, true, 0, 0));
        assertThrows(IllegalArgumentException.class, () -> mail.list(A, true, 0, 101));
        assertThrows(IllegalArgumentException.class, () -> mail.list("100000000099", false, 0, 1));
        assertThrows(IllegalArgumentException.class, () -> mail.deliver(A, "bad", "x", "y", 1, "", -1, 0));
        assertEquals(1, mail.list(A, true, 0, 100).size());
    }

    @Test
    void concurrentDeliveryDeduplicatesAndReplayPreservesReadState() throws Exception {
        var gate = new CyclicBarrier(4);
        try (var pool = Executors.newFixedThreadPool(4)) {
            var results = new ArrayList<Future<String>>();
            for (int i = 0; i < 4; i++) {
                results.add(pool.submit(() -> {
                    gate.await(5, TimeUnit.SECONDS);
                    return deliver(A, "batch", 100);
                }));
            }
            String id = results.getFirst().get(10, TimeUnit.SECONDS);
            for (var result : results) {
                assertEquals(id, result.get(10, TimeUnit.SECONDS));
            }
            assertEquals(1, mail.markRead(A, List.of(id), false));
            assertEquals(id, deliver(A, "batch", 100));
            assertThrows(IllegalStateException.class, () -> deliver(A, "batch", 101));
            assertTrue(mail.list(A, true, 0, 100).isEmpty());
            assertEquals(1, mail.list(A, false, 0, 100).size());
        }
    }

    @Test
    void singleClaimAndCleanupPreservePendingRewardsAndDeliveryKeys() {
        String reward = deliver(A, "first", 1);
        String pending = deliver(A, "pending", 2);
        String note = mail.deliver(A, "note", "note", "sender", 3, "", 0, 0);
        String unread = mail.deliver(A, "unread", "note", "sender", 4, "", 0, 0);
        String other = deliver(B, "first", 1);
        assertThrows(IllegalArgumentException.class, () -> mail.claim(A, List.of(reward, other), false));
        assertEquals(new Balance(0, 0), wallets.balance(A));
        assertEquals(new Claim(List.of(reward), 100, 25, 100, 25), mail.claim(A, List.of(reward), false));
        assertEquals(new Claim(List.of(), 0, 0, 100, 25), mail.claim(A, List.of(reward, note), false));
        assertEquals(2, mail.markRead(A, List.of(note, pending), false));
        assertThrows(IllegalArgumentException.class, () -> mail.deleteRead(A, List.of(reward, other), false));
        assertEquals(1, mail.deleteRead(A, List.of(reward, pending, unread), false));
        assertEquals(0, mail.deleteRead(A, List.of(reward), false));
        assertEquals(1, mail.deleteRead(A, List.of(), true));
        assertEquals(reward, deliver(A, "first", 1));
        assertEquals(List.of(unread, pending), mail.list(A, false, 0, 100).stream().map(Letter::mailId).toList());
        assertEquals(List.of(other), mail.list(B, true, 0, 100).stream().map(Letter::mailId).toList());
        assertEquals(new Claim(List.of(pending), 100, 25, 200, 50), mail.claim(A, List.of(), true));
        assertEquals(1, mail.deleteRead(A, List.of(), true));
        assertEquals(1, mail.list(A, true, 0, 100).size());
    }

    @Test
    void batchOverflowRollsBackEarlierCreditsAndMailState() {
        wallets.change(A, "initial", 1, Long.MAX_VALUE - 25);
        deliver(A, "first", 1);
        deliver(A, "second", 2);
        assertThrows(IllegalStateException.class, () -> mail.claim(A, List.of(), true));
        assertEquals(new Balance(1, Long.MAX_VALUE - 25), wallets.balance(A));
        assertEquals(1, jdbc.queryForObject("SELECT COUNT(*) FROM wallet_entry", Integer.class));
        var letters = mail.list(A, true, 0, 100);
        assertEquals(2, letters.size());
        assertTrue(letters.stream().noneMatch(Letter::claimed));
    }

    @Test
    void concurrentSingleAndBatchClaimsCreditEachLetterOnce() throws Exception {
        var first = deliver(A, "first", 1);
        var second = deliver(A, "second", 2);
        var gate = new CyclicBarrier(2);
        try (var pool = Executors.newFixedThreadPool(2)) {
            var single = pool.submit(() -> {
                gate.await(5, TimeUnit.SECONDS);
                return mail.claim(A, List.of(first), false);
            });
            var batch = pool.submit(() -> {
                gate.await(5, TimeUnit.SECONDS);
                return mail.claim(A, List.of(), true);
            });
            var one = single.get(10, TimeUnit.SECONDS);
            var all = batch.get(10, TimeUnit.SECONDS);
            var ids = new ArrayList<>(one.mailIds());
            ids.addAll(all.mailIds());
            assertEquals(List.of(first, second), ids);
            assertEquals(200, one.gold() + all.gold());
            assertEquals(50, one.ore() + all.ore());
        }
        assertEquals(new Claim(List.of(), 0, 0, 200, 50), mail.claim(A, List.of(), true));
        assertEquals(2, jdbc.queryForObject("SELECT COUNT(*) FROM wallet_entry", Integer.class));
        assertTrue(mail.list(A, false, 0, 100).stream().allMatch(row -> row.read() && row.claimed()));
    }
}
