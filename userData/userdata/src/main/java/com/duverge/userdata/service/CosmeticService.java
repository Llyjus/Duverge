package com.duverge.userdata.service;

import java.util.List;
import java.util.Map;

import org.springframework.stereotype.Service;
import org.springframework.transaction.PlatformTransactionManager;
import org.springframework.transaction.support.TransactionTemplate;

import com.duverge.userdata.entity.PlayerCosmetic;
import com.duverge.userdata.internal.infra.LimitedDatabaseExecutor;
import com.duverge.userdata.repository.CosmeticRepository;
import com.duverge.userdata.repository.UserRepository;

@Service
public class CosmeticService {
    public record Unlock(String kind, int cosmeticId) { }

    private static final Map<String, Integer> LIMITS = Map.of("portrait", 8, "frame", 4, "card", 5, "home", 4);
    private final CosmeticRepository cosmetics;
    private final UserRepository users;
    private final LimitedDatabaseExecutor database;
    private final TransactionTemplate transactions;

    public CosmeticService(CosmeticRepository cosmetics, UserRepository users, LimitedDatabaseExecutor database,
            PlatformTransactionManager transactionManager) {
        this.cosmetics = cosmetics;
        this.users = users;
        this.database = database;
        this.transactions = new TransactionTemplate(transactionManager);
    }

    public List<Unlock> list(String playerId) {
        validatePlayer(playerId);
        return database.execute(() -> {
            var rows = cosmetics.list(playerId);
            if (rows.isEmpty() && users.findAccountIdByPlayerId(playerId).isEmpty()) {
                throw new IllegalArgumentException("Unknown player");
            }
            return rows.stream().map(row -> new Unlock(row.getKind(), row.getCosmeticId())).toList();
        });
    }

    // Only trusted reward processing calls this method. Join its transaction
    // and lock the owner before checking for an existing grant.
    public boolean unlock(String playerId, String kind, int cosmeticId, String sourceId) {
        validatePlayer(playerId);
        if (kind == null || cosmeticId < 1 || cosmeticId > LIMITS.getOrDefault(kind, 0)
                || sourceId == null || sourceId.isBlank() || sourceId.length() > 255
                || !sourceId.equals(sourceId.strip())) {
            throw new IllegalArgumentException("Invalid cosmetic grant");
        }
        return database.execute(() -> transactions.execute(status -> {
            var owner = users.lockByPlayerId(playerId).orElseThrow(() -> new IllegalArgumentException("Unknown player"));
            if (cosmetics.existsByUserIdAndKindAndCosmeticId(owner.getId(), kind, cosmeticId)) {
                return false;
            }
            cosmetics.save(new PlayerCosmetic(owner.getId(), kind, cosmeticId, sourceId));
            return true;
        }));
    }

    private static void validatePlayer(String playerId) {
        if (playerId == null || !playerId.matches("[1-9][0-9]{11}")) {
            throw new IllegalArgumentException("Invalid player ID");
        }
    }
}
