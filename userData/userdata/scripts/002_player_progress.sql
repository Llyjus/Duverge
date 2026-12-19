-- Existing accounts acquire an initial progress row on first access.
CREATE TABLE IF NOT EXISTS player_progress (
    user_id BIGINT NOT NULL PRIMARY KEY,
    player_level INT NOT NULL DEFAULT 1,
    experience INT NOT NULL DEFAULT 0,
    ranked_points INT NOT NULL DEFAULT 0,
    solo_league_points INT NOT NULL DEFAULT 0,
    duo_league_points INT NOT NULL DEFAULT 0,
    CONSTRAINT fk_player_progress_user FOREIGN KEY (user_id) REFERENCES users (id)
);
