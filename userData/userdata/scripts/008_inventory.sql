CREATE TABLE IF NOT EXISTS item_catalog (
    item_id VARCHAR(128) NOT NULL PRIMARY KEY,
    name VARCHAR(255) NOT NULL,
    description VARCHAR(2048) NOT NULL DEFAULT '',
    icon_key VARCHAR(255) NOT NULL DEFAULT '',
    rarity INT NOT NULL,
    CONSTRAINT ck_item_catalog_rarity CHECK (rarity BETWEEN 0 AND 3)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE IF NOT EXISTS player_item (
    user_id BIGINT NOT NULL,
    item_id VARCHAR(128) NOT NULL,
    quantity BIGINT NOT NULL,
    PRIMARY KEY (user_id, item_id),
    CONSTRAINT ck_player_item_quantity CHECK (quantity >= 0),
    CONSTRAINT fk_player_item_user FOREIGN KEY (user_id) REFERENCES users (id),
    CONSTRAINT fk_player_item_catalog FOREIGN KEY (item_id) REFERENCES item_catalog (item_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;
