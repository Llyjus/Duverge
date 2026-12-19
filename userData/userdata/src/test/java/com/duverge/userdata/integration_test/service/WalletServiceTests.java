package com.duverge.userdata.integration_test.service;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertThrows;

import java.util.ArrayList;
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

import com.duverge.userdata.service.WalletService;
import com.duverge.userdata.service.WalletService.Balance;

@DataJpaTest(properties = "spring.jpa.hibernate.ddl-auto=create-drop")
@Import({WalletService.class, PlayerProgressServiceTests.TestBeans.class})
@Transactional(propagation = Propagation.NOT_SUPPORTED)
class WalletServiceTests {
    private static final String A = "100000000001";
    private static final String B = "100000000002";
    @Autowired private JdbcTemplate jdbc;
    @Autowired private WalletService wallets;
    @Autowired private PlatformTransactionManager manager;

    @BeforeEach
    void prepare() {
        jdbc.update("DELETE FROM wallet_entry");
        jdbc.update("DELETE FROM wallet");
        jdbc.update("DELETE FROM users");
        jdbc.update("INSERT INTO users (account_id, password, player_id) VALUES ('a','a',?), ('b','b',?)", A, B);
    }

    @Test
    void replayReturnsOriginalReceiptAndSourceIsScopedToPlayer() {
        assertEquals(new Balance(0, 0), wallets.balance(A));
        assertEquals(0, jdbc.queryForObject("SELECT COUNT(*) FROM wallet", Integer.class));
        assertThrows(IllegalArgumentException.class, () -> wallets.balance("100000000099"));
        assertThrows(IllegalArgumentException.class, () -> wallets.change(A, " ", 1, 0));
        assertThrows(IllegalArgumentException.class, () -> wallets.change("100000000099", "mail", 1, 0));
        var receipt = wallets.change(A, "mail", 50, 20);
        wallets.change(B, "mail", 30, 0);
        wallets.change(A, "cost", -20, -7);
        assertEquals(receipt, wallets.change(A, "mail", 50, 20));
        assertThrows(IllegalStateException.class, () -> wallets.change(A, "mail", 50, 21));
        assertEquals(new Balance(30, 13), wallets.balance(A));
        assertEquals(new Balance(30, 0), wallets.balance(B));
        assertEquals(3, entries());
    }

    @Test
    void failedChangeRollsBackBothCurrenciesAndSource() {
        assertThrows(IllegalStateException.class, () -> wallets.change(A, "cost", 1, -1));
        assertEquals(0, jdbc.queryForObject("SELECT COUNT(*) FROM wallet", Integer.class));
        wallets.change(A, "initial", 10, Long.MAX_VALUE);
        assertThrows(IllegalStateException.class, () -> wallets.change(A, "cost", -1, 1));
        assertThrows(IllegalStateException.class, () -> wallets.change(A, "cost", Long.MIN_VALUE, -1));
        assertEquals(new Balance(10, Long.MAX_VALUE), wallets.balance(A));
        assertEquals(1, entries());
        assertEquals(new Balance(0, 0), wallets.change(A, "cost", -10, -Long.MAX_VALUE));
    }

    @Test
    void changeRollsBackWithOuterClaimTransaction() {
        var transaction = new TransactionTemplate(manager);
        assertThrows(IllegalStateException.class, () -> transaction.executeWithoutResult(status -> {
            wallets.change(A, "claim", 20, 2);
            throw new IllegalStateException("claim failed");
        }));
        assertEquals(new Balance(0, 0), wallets.balance(A));
        assertEquals(0, entries());
        assertEquals(new Balance(20, 2), wallets.change(A, "claim", 20, 2));
    }

    @Test
    void concurrentReplayAndCompetingDebitsAreSerialized() throws Exception {
        var gate = new CyclicBarrier(4);
        try (var pool = Executors.newFixedThreadPool(4)) {
            var credits = new ArrayList<Future<Balance>>();
            for (int i = 0; i < 4; i++) {
                credits.add(pool.submit(() -> {
                    gate.await(5, TimeUnit.SECONDS);
                    return wallets.change(A, "award", 10, 5);
                }));
            }
            for (var credit : credits) {
                assertEquals(new Balance(10, 5), credit.get(10, TimeUnit.SECONDS));
            }
            var debits = new ArrayList<Future<Integer>>();
            for (int i = 0; i < 4; i++) {
                String source = "purchase-" + i;
                debits.add(pool.submit(() -> {
                    gate.await(5, TimeUnit.SECONDS);
                    try {
                        wallets.change(A, source, -4, -2);
                        return 1;
                    } catch (IllegalStateException insufficient) {
                        return 0;
                    }
                }));
            }
            int successful = 0;
            for (var debit : debits) {
                successful += debit.get(10, TimeUnit.SECONDS);
            }
            assertEquals(2, successful);
            assertEquals(3, entries());
            assertEquals(new Balance(2, 1), wallets.balance(A));
        }
    }

    private int entries() {
        return jdbc.queryForObject("SELECT COUNT(*) FROM wallet_entry", Integer.class);
    }
}
