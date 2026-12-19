-- Both directions share one row, including while a request is pending.
CREATE TABLE IF NOT EXISTS friendship (
    id BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY,
    low_user_id BIGINT NOT NULL,
    high_user_id BIGINT NOT NULL,
    requested_by_low BOOLEAN NOT NULL,
    accepted BOOLEAN NOT NULL,
    CONSTRAINT ck_friendship_pair CHECK (low_user_id < high_user_id),
    CONSTRAINT uk_friendship_pair UNIQUE (low_user_id, high_user_id),
    INDEX ix_friendship_high (high_user_id, low_user_id),
    CONSTRAINT fk_friendship_low FOREIGN KEY (low_user_id) REFERENCES users (id),
    CONSTRAINT fk_friendship_high FOREIGN KEY (high_user_id) REFERENCES users (id)
) ENGINE=InnoDB;
