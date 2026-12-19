-- Keep delivery keys and receipts after removing messages from the mailbox.
SET @ddl = IF(EXISTS(SELECT 1 FROM information_schema.columns
    WHERE table_schema = DATABASE() AND table_name = 'player_mail' AND column_name = 'deleted'),
    'SELECT 1', 'ALTER TABLE player_mail ADD COLUMN deleted BOOLEAN NOT NULL DEFAULT FALSE');
PREPARE stmt FROM @ddl;
EXECUTE stmt;
DEALLOCATE PREPARE stmt;
