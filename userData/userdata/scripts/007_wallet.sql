-- Wallet rows are created lazily on the first successful change.
CREATE TABLE IF NOT EXISTS wallet (
    user_id BIGINT NOT NULL PRIMARY KEY,
    gold BIGINT NOT NULL DEFAULT 0,
    ore BIGINT NOT NULL DEFAULT 0,
    CONSTRAINT ck_wallet_balance CHECK (gold >= 0 AND ore >= 0),
    CONSTRAINT fk_wallet_user FOREIGN KEY (user_id) REFERENCES users (id)
) ENGINE=InnoDB;

CREATE TABLE IF NOT EXISTS wallet_entry (
    id BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY,
    user_id BIGINT NOT NULL,
    source_id VARCHAR(255) NOT NULL,
    gold_delta BIGINT NOT NULL,
    ore_delta BIGINT NOT NULL,
    gold_after BIGINT NOT NULL,
    ore_after BIGINT NOT NULL,
    CONSTRAINT uk_wallet_user_source UNIQUE (user_id, source_id),
    CONSTRAINT ck_wallet_entry_balance CHECK (gold_after >= 0 AND ore_after >= 0),
    CONSTRAINT fk_wallet_entry_user FOREIGN KEY (user_id) REFERENCES users (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;
