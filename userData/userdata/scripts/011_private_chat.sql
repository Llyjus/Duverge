-- Durable one-to-one history. The expiring messages table only holds RPC receipts.
CREATE TABLE IF NOT EXISTS private_chat (
    id BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY,
    message_id VARCHAR(36) NOT NULL,
    sender_id VARCHAR(12) NOT NULL,
    recipient_id VARCHAR(12) NOT NULL,
    message_type VARCHAR(16) NOT NULL,
    content TEXT NOT NULL,
    sent_at_unix_millis BIGINT NOT NULL,
    is_read BOOLEAN NOT NULL DEFAULT FALSE,
    CONSTRAINT uk_private_chat_message UNIQUE (message_id),
    CONSTRAINT ck_private_chat_pair CHECK (sender_id <> recipient_id),
    CONSTRAINT ck_private_chat_type CHECK (message_type IN ('text', 'emoji', 'room_invite')),
    CONSTRAINT ck_private_chat_content CHECK (OCTET_LENGTH(content) BETWEEN 1 AND 8192),
    INDEX ix_private_chat_sender (sender_id, id),
    INDEX ix_private_chat_recipient (recipient_id, id),
    INDEX ix_private_chat_pair (recipient_id, sender_id, id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_bin;
