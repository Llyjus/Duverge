package com.duverge.userdata.service;

import org.springframework.stereotype.Service;
import org.springframework.transaction.PlatformTransactionManager;
import org.springframework.transaction.support.TransactionTemplate;

import com.duverge.userdata.entity.Wallet;
import com.duverge.userdata.entity.WalletEntry;
import com.duverge.userdata.internal.infra.LimitedDatabaseExecutor;
import com.duverge.userdata.repository.UserRepository;
import com.duverge.userdata.repository.WalletEntryRepository;
import com.duverge.userdata.repository.WalletRepository;

@Service
public class WalletService {
    public record Balance(long gold, long ore) { }

    private final UserRepository users;
    private final WalletRepository wallets;
    private final WalletEntryRepository entries;
    private final LimitedDatabaseExecutor database;
    private final TransactionTemplate transactions;

    public WalletService(UserRepository users, WalletRepository wallets, WalletEntryRepository entries,
            LimitedDatabaseExecutor database, PlatformTransactionManager transactionManager) {
        this.users = users;
        this.wallets = wallets;
        this.entries = entries;
        this.database = database;
        this.transactions = new TransactionTemplate(transactionManager);
    }

    public Balance balance(String playerId) {
        validatePlayerId(playerId);
        return database.execute(() -> wallets.balance(playerId)
                .map(row -> new Balance(row.getGold(), row.getOre()))
                .orElseThrow(() -> new IllegalArgumentException("Unknown player")));
    }

    // REQUIRED joins the caller's transaction. Lock the owner before any claim
    // or wallet rows, including when a wallet does not exist yet.
    public Balance change(String playerId, String sourceId, long goldDelta, long oreDelta) {
        validatePlayerId(playerId);
        if (sourceId == null || sourceId.isBlank() || !sourceId.equals(sourceId.strip()) || sourceId.length() > 255) {
            throw new IllegalArgumentException("Invalid wallet source");
        }
        return database.execute(() -> transactions.execute(status -> {
            var owner = users.lockByPlayerId(playerId).orElseThrow(() ->
                    new IllegalArgumentException("Unknown player"));
            var wallet = wallets.lockById(owner.getId());
            var previous = entries.findByUserIdAndSourceId(owner.getId(), sourceId);
            if (previous.isPresent()) {
                var entry = previous.get();
                if (!entry.matches(goldDelta, oreDelta)) {
                    throw new IllegalStateException("Wallet source already used with different amounts");
                }
                return new Balance(entry.getGoldAfter(), entry.getOreAfter());
            }
            var row = wallet.orElseGet(() -> wallets.save(new Wallet(owner)));
            row.change(goldDelta, oreDelta);
            entries.save(new WalletEntry(owner.getId(), sourceId, goldDelta, oreDelta, row));
            return new Balance(row.getGold(), row.getOre());
        }));
    }

    private static void validatePlayerId(String playerId) {
        if (playerId == null || !playerId.matches("[1-9][0-9]{11}")) {
            throw new IllegalArgumentException("Invalid player ID");
        }
    }
}
