package com.duverge.userdata.repository;

import java.util.List;

import org.springframework.data.jpa.repository.Query;
import org.springframework.data.repository.Repository;

import com.duverge.userdata.entity.PlayerItem;

public interface InventoryRepository extends Repository<PlayerItem, PlayerItem.Key> {
    interface Row {
        String getItemId();
        String getName();
        String getDescription();
        String getIconKey();
        long getQuantity();
        int getRarity();
    }

    @Query(value = """
            SELECT c.item_id AS itemId, c.name, c.description, c.icon_key AS iconKey, p.quantity, c.rarity
            FROM users u JOIN player_item p ON p.user_id = u.id
            JOIN item_catalog c ON c.item_id = p.item_id
            WHERE u.player_id = ?1 AND p.quantity > 0
            ORDER BY p.item_id
            LIMIT ?3 OFFSET ?2
            """, nativeQuery = true)
    List<Row> list(String playerId, int offset, int limit);
}
