package com.duverge.userdata.repository;

import java.util.List;
import java.util.Optional;

import org.springframework.data.jpa.repository.JpaRepository;
import org.springframework.data.jpa.repository.Query;

import com.duverge.userdata.entity.Friendship;

public interface FriendshipRepository extends JpaRepository<Friendship, Long> {
    Optional<Friendship> findByLowUserIdAndHighUserId(long low, long high);

    @Query(value = """
            SELECT peer.player_id
            FROM users actor
            JOIN friendship f ON (actor.id = f.low_user_id OR actor.id = f.high_user_id)
            JOIN users peer ON peer.id = CASE WHEN actor.id = f.low_user_id
                THEN f.high_user_id ELSE f.low_user_id END
            WHERE actor.player_id = ?1 AND (
                (?2 = 'friends' AND f.accepted)
                OR (NOT f.accepted AND ?2 = 'incoming' AND f.requested_by_low = (peer.id = f.low_user_id))
                OR (NOT f.accepted AND ?2 = 'outgoing' AND f.requested_by_low = (actor.id = f.low_user_id))
            )
            ORDER BY peer.player_id
            LIMIT ?4 OFFSET ?3
            """, nativeQuery = true)
    List<String> list(String playerId, String kind, int offset, int limit);
}
