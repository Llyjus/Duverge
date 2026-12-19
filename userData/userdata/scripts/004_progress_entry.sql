CREATE TABLE IF NOT EXISTS progress_entry (
    id BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY,
    completion_id VARCHAR(255) NOT NULL,
    user_id BIGINT NOT NULL,
    experience INT NOT NULL,
    ranked_delta INT NOT NULL,
    solo_league_delta INT NOT NULL,
    duo_league_delta INT NOT NULL,
    CONSTRAINT uk_progress_match_user UNIQUE (completion_id, user_id),
    CONSTRAINT fk_progress_entry_user FOREIGN KEY (user_id) REFERENCES users (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;
