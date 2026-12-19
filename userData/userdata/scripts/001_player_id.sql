-- MySQL 8.4. Run against the userData schema before deployment.
-- Existing rows can also be initialized lazily by the service.
SET @ddl = IF(EXISTS(SELECT 1 FROM information_schema.columns
    WHERE table_schema = DATABASE() AND table_name = 'users' AND column_name = 'player_id'),
    'SELECT 1', 'ALTER TABLE users ADD COLUMN player_id VARCHAR(12) NULL');
PREPARE stmt FROM @ddl;
EXECUTE stmt;
DEALLOCATE PREPARE stmt;

SET @ddl = IF(EXISTS(SELECT 1 FROM information_schema.statistics
    WHERE table_schema = DATABASE() AND table_name = 'users'
    AND index_name = 'uk_users_player_id' AND non_unique = 0),
    'SELECT 1', 'ALTER TABLE users ADD UNIQUE KEY uk_users_player_id (player_id)');
PREPARE stmt FROM @ddl;
EXECUTE stmt;
DEALLOCATE PREPARE stmt;

-- Repeat this bounded update until remaining = 0. Unique collisions stay NULL.
UPDATE IGNORE users
SET player_id = CAST(100000000000 + FLOOR(RAND() * 900000000000) AS CHAR)
WHERE player_id IS NULL ORDER BY id LIMIT 10000;
SELECT COUNT(*) AS remaining FROM users WHERE player_id IS NULL;
