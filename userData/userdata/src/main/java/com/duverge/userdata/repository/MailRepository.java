package com.duverge.userdata.repository;

import java.util.List;
import java.util.Optional;

import org.springframework.data.jpa.repository.JpaRepository;
import org.springframework.data.jpa.repository.Lock;
import org.springframework.data.jpa.repository.Modifying;
import org.springframework.data.jpa.repository.Query;

import com.duverge.userdata.entity.PlayerMail;

import jakarta.persistence.LockModeType;

public interface MailRepository extends JpaRepository<PlayerMail, Long> {
    @Query(value = """
            SELECT m.* FROM player_mail m JOIN users u ON u.id = m.user_id
            WHERE u.player_id = ?1 AND m.deleted = FALSE AND (?2 = FALSE OR m.is_read = FALSE)
            ORDER BY m.sent_at_unix DESC, m.id DESC
            LIMIT ?4 OFFSET ?3
            """, nativeQuery = true)
    List<PlayerMail> list(String playerId, boolean unreadOnly, int offset, int limit);

    Optional<PlayerMail> findByUserIdAndBatchId(Long userId, String batchId);

    @Lock(LockModeType.PESSIMISTIC_WRITE)
    @Query("select m from PlayerMail m where m.userId = ?1 and m.mailId in ?2 order by m.id")
    List<PlayerMail> lockSelected(Long userId, List<String> mailIds);

    @Modifying
    @Query("update PlayerMail m set m.read = true where m.userId = ?1 and m.deleted = false and m.read = false")
    int markAllRead(Long userId);

    @Modifying
    @Query("update PlayerMail m set m.read = true where m.userId = ?1 and m.deleted = false and m.read = false and m.mailId in ?2")
    int markSelectedRead(Long userId, List<String> mailIds);

    @Lock(LockModeType.PESSIMISTIC_WRITE)
    @Query("""
            select m from PlayerMail m where m.userId = ?1 and m.deleted = false
                and m.claimed = false and (m.gold > 0 or m.ore > 0) order by m.id
            """)
    List<PlayerMail> lockClaimable(Long userId);

    @Modifying
    @Query("""
            update PlayerMail m set m.deleted = true where m.userId = ?1 and m.deleted = false
                and m.read = true and (m.claimed = true or (m.gold = 0 and m.ore = 0))
            """)
    int deleteAllRead(Long userId);

    @Modifying
    @Query("""
            update PlayerMail m set m.deleted = true where m.userId = ?1 and m.deleted = false
                and m.read = true and (m.claimed = true or (m.gold = 0 and m.ore = 0)) and m.mailId in ?2
            """)
    int deleteSelectedRead(Long userId, List<String> mailIds);
}
