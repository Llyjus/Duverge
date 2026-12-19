package com.duverge.userdata.repository;

import java.util.List;
import java.util.Optional;

import org.springframework.data.jpa.repository.Query;
import org.springframework.data.repository.Repository;

import com.duverge.userdata.entity.MatchResult;

public interface MatchHistoryRepository extends Repository<MatchResult, Long> {
    @Query("""
            select case when own.rankedPoints > 0 then
                (select count(p) + 1 from PlayerProgress p where p.rankedPoints > own.rankedPoints)
                else 0L end
            from PlayerProgress own where own.user.playerId = ?1
            """)
    Optional<Long> rankedPosition(String playerId);

    interface Row {
        Long getResultId();
        String getRoomType();
        String getGameMode();
        long getCompletedMillis();
        int getWinnerTeamId();
        int getOwnTeam();
        int getOwnRank();
        String getAccountId();
        int getTeamId();
        int getFinishRank();
    }

    // Page matches before expanding participants so even a one-match page
    // returns the complete roster. Do not fetch the raw settlement.
    @Query(value = """
            SELECT page.id AS resultId, page.room_type AS roomType, page.game_mode AS gameMode,
                   page.completed_at_unix_millis AS completedMillis, page.winner_team_id AS winnerTeamId,
                   page.team_id AS ownTeam, page.finish_rank AS ownRank,
                   p.account_id AS accountId, p.team_id AS teamId, p.finish_rank AS finishRank
            FROM (
                SELECT m.id, m.room_type, m.game_mode, m.completed_at_unix_millis, m.winner_team_id,
                       own.team_id, own.finish_rank
                FROM match_participant own JOIN match_result m ON m.id = own.result_id
                WHERE own.account_id = ?1
                ORDER BY m.completed_at_unix_millis DESC, m.id DESC
                LIMIT ?3 OFFSET ?2
            ) page JOIN match_participant p ON p.result_id = page.id
            ORDER BY page.completed_at_unix_millis DESC, page.id DESC, p.team_id, p.account_id
            """, nativeQuery = true)
    List<Row> recent(String accountId, int offset, int limit);

    interface Identity {
        String getAccountId();
        String getPlayerId();
    }

    @Query("select u.accountId as accountId, u.playerId as playerId from User u where u.accountId in ?1")
    List<Identity> identities(List<String> accounts);
}
