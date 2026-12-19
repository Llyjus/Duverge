-- ID zero is the default appearance and needs no grant.
CREATE TABLE IF NOT EXISTS player_cosmetic (
    id BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY,
    user_id BIGINT NOT NULL,
    kind VARCHAR(16) NOT NULL,
    cosmetic_id INT NOT NULL,
    source_id VARCHAR(255) NOT NULL,
    unlocked_at_unix_millis BIGINT NOT NULL,
    CONSTRAINT uk_player_cosmetic UNIQUE (user_id, kind, cosmetic_id),
    CONSTRAINT fk_player_cosmetic_user FOREIGN KEY (user_id) REFERENCES users (id),
    CONSTRAINT ck_player_cosmetic_range CHECK (
        (kind = 'portrait' AND cosmetic_id BETWEEN 1 AND 8) OR
        (kind = 'frame' AND cosmetic_id BETWEEN 1 AND 4) OR
        (kind = 'card' AND cosmetic_id BETWEEN 1 AND 5) OR
        (kind = 'home' AND cosmetic_id BETWEEN 1 AND 4)
    )
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;
