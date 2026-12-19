-- Keep rank lookups bounded to the score index.
SET @ddl = IF(EXISTS(SELECT 1 FROM information_schema.statistics
    WHERE table_schema = DATABASE() AND table_name = 'player_progress'
    AND index_name = 'ix_progress_ranked_points'),
    'SELECT 1', 'CREATE INDEX ix_progress_ranked_points ON player_progress (ranked_points)');
PREPARE stmt FROM @ddl;
EXECUTE stmt;
DEALLOCATE PREPARE stmt;
