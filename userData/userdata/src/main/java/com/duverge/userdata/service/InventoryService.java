package com.duverge.userdata.service;

import java.util.List;

import org.springframework.stereotype.Service;

import com.duverge.userdata.internal.infra.LimitedDatabaseExecutor;
import com.duverge.userdata.repository.InventoryRepository;
import com.duverge.userdata.repository.UserRepository;

@Service
public class InventoryService {
    public record Item(String itemId, String name, String description, String iconKey, long quantity, int rarity) { }

    private final InventoryRepository inventory;
    private final UserRepository users;
    private final LimitedDatabaseExecutor database;

    public InventoryService(InventoryRepository inventory, UserRepository users, LimitedDatabaseExecutor database) {
        this.inventory = inventory;
        this.users = users;
        this.database = database;
    }

    public List<Item> list(String playerId, int offset, int limit) {
        if (playerId == null || !playerId.matches("[1-9][0-9]{11}")
                || offset < 0 || offset > 1_000_000 || limit < 1 || limit > 100) {
            throw new IllegalArgumentException("Invalid inventory page");
        }
        return database.execute(() -> {
            var rows = inventory.list(playerId, offset, limit);
            if (rows.isEmpty() && users.findAccountIdByPlayerId(playerId).isEmpty()) {
                throw new IllegalArgumentException("Unknown player");
            }
            return rows.stream().map(row -> new Item(row.getItemId(), row.getName(), row.getDescription(),
                    row.getIconKey(), row.getQuantity(), row.getRarity())).toList();
        });
    }
}
