CREATE TABLE IF NOT EXISTS match_result (
    id BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY,
    completion_id VARCHAR(255) NOT NULL UNIQUE,
    instance_id VARCHAR(255) NOT NULL UNIQUE,
    room_id VARCHAR(255) NOT NULL,
    room_type VARCHAR(16) NOT NULL,
    game_mode VARCHAR(16) NOT NULL,
    completed_at_unix_millis BIGINT NOT NULL,
    winner_team_id INT NOT NULL,
    settlement_json LONGTEXT NOT NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;

CREATE TABLE IF NOT EXISTS match_participant (
    result_id BIGINT NOT NULL,
    account_id VARCHAR(255) NOT NULL,
    team_id INT NOT NULL,
    finish_rank INT NOT NULL,
    PRIMARY KEY (result_id, account_id),
    INDEX ix_match_participant_account (account_id, result_id),
    CONSTRAINT fk_match_participant_result FOREIGN KEY (result_id) REFERENCES match_result (id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;
