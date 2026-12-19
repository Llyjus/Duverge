package com.duverge.userdata.integration_test.service;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.junit.jupiter.api.Assertions.assertTrue;

import java.util.List;

import org.junit.jupiter.api.BeforeEach;
import org.junit.jupiter.api.Test;
import org.springframework.beans.factory.annotation.Autowired;
import org.springframework.boot.data.jpa.test.autoconfigure.DataJpaTest;
import org.springframework.context.annotation.Import;
import org.springframework.dao.DataIntegrityViolationException;
import org.springframework.jdbc.core.JdbcTemplate;

import com.duverge.userdata.service.InventoryService;
import com.duverge.userdata.service.InventoryService.Item;

@DataJpaTest(properties = "spring.jpa.hibernate.ddl-auto=create-drop")
@Import({InventoryService.class, PlayerProgressServiceTests.TestBeans.class})
class InventoryServiceTests {
    private static final String A = "100000000001";
    private static final String B = "100000000002";
    @Autowired private JdbcTemplate jdbc;
    @Autowired private InventoryService inventory;

    @BeforeEach
    void prepare() {
        jdbc.update("INSERT INTO users (account_id, password, player_id) VALUES ('a','a',?), ('b','b',?)", A, B);
        jdbc.update("""
                INSERT INTO item_catalog (item_id, name, description, icon_key, rarity) VALUES
                ('d','Test D','detail','icon_d',3), ('c','Test C','','',2),
                ('b','Test B','','',1), ('a','测试 A','说明','icon_a',0)
                """);
    }

    private void hold(String player, String item, long quantity) {
        jdbc.update("""
                INSERT INTO player_item (user_id, item_id, quantity)
                SELECT id, ?, ? FROM users WHERE player_id = ?
                """, item, quantity, player);
    }

    @Test
    void onlyPositiveOwnedItemsAppearInStableOrder() {
        hold(A, "d", Long.MAX_VALUE);
        hold(A, "b", 0);
        hold(A, "a", 1);
        hold(B, "a", 42);
        hold(B, "c", 2);
        var first = new Item("a", "测试 A", "说明", "icon_a", 1, 0);
        var last = new Item("d", "Test D", "detail", "icon_d", Long.MAX_VALUE, 3);
        assertEquals(List.of(first, last), inventory.list(A, 0, 100));
        assertEquals(List.of(first), inventory.list(A, 0, 1));
        assertEquals(List.of(last), inventory.list(A, 1, 1));
        assertTrue(inventory.list(A, 2, 1).isEmpty());
        assertEquals(42, inventory.list(B, 0, 1).getFirst().quantity());
    }

    @Test
    void emptyInventoryDoesNotGrantCatalogItemsAndRequestsAreBounded() {
        assertTrue(inventory.list(A, 0, 100).isEmpty());
        assertTrue(inventory.list(A, 1_000_000, 1).isEmpty());
        assertEquals(0, jdbc.queryForObject("SELECT COUNT(*) FROM player_item", Integer.class));
        assertThrows(IllegalArgumentException.class, () -> inventory.list("a", 0, 1));
        assertThrows(IllegalArgumentException.class, () -> inventory.list("100000000099", 0, 1));
        assertThrows(IllegalArgumentException.class, () -> inventory.list(A, -1, 1));
        assertThrows(IllegalArgumentException.class, () -> inventory.list(A, 1_000_001, 1));
        assertThrows(IllegalArgumentException.class, () -> inventory.list(A, 0, 0));
        assertThrows(IllegalArgumentException.class, () -> inventory.list(A, 0, 101));
    }

    @Test
    void catalogAndQuantityConstraintsRejectInvalidRows() {
        assertThrows(DataIntegrityViolationException.class,
                () -> jdbc.update("UPDATE item_catalog SET rarity=4 WHERE item_id='a'"));
        assertThrows(DataIntegrityViolationException.class, () -> hold(A, "a", -1));
        assertThrows(DataIntegrityViolationException.class, () -> hold(A, "unknown", 1));
    }
}
