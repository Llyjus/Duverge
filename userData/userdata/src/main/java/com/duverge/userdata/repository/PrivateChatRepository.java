package com.duverge.userdata.repository;

import java.util.List;
import java.util.Optional;

import org.springframework.data.domain.Pageable;
import org.springframework.data.jpa.repository.Modifying;
import org.springframework.data.jpa.repository.Query;
import org.springframework.data.repository.Repository;

import com.duverge.userdata.entity.PrivateChat;

public interface PrivateChatRepository extends Repository<PrivateChat, Long> {
    PrivateChat save(PrivateChat row);

    Optional<PrivateChat> findByMessageId(String messageId);

    @Query("""
            select c from PrivateChat c where c.id > ?3 and (
                (c.senderId = ?1 and (?2 = '' or c.recipientId = ?2)) or
                (c.recipientId = ?1 and (?2 = '' or c.senderId = ?2)))
            order by c.id
            """)
    List<PrivateChat> history(String playerId, String peerId, long after, Pageable page);

    @Query("""
            select c from PrivateChat c where (?3 = 0 or c.id < ?3) and (
                (c.senderId = ?1 and c.recipientId = ?2) or
                (c.recipientId = ?1 and c.senderId = ?2))
            order by c.id desc
            """)
    List<PrivateChat> older(String playerId, String peerId, long before, Pageable page);

    long countByRecipientIdAndReadFalse(String recipientId);

    interface Summary {
        String getPeerId();
        PrivateChat getLatest();
        long getUnreadCount();
    }

    // Group the full inbox before applying the cursor so older messages
    // cannot bring an already returned conversation back on the next page.
    @Query("""
            select s.peer as peerId, c as latest, s.unread as unreadCount
            from PrivateChat c join (
                select m.peer as peer, max(m.messageCursor) as latestId, sum(m.unread) as unread
                from (
                    select a.recipientId as peer, a.id as messageCursor, 0 as unread
                    from PrivateChat a where a.senderId = ?1
                    union all
                    select b.senderId as peer, b.id as messageCursor, case when b.read then 0 else 1 end as unread
                    from PrivateChat b where b.recipientId = ?1
                ) m
                group by m.peer
            ) s on c.id = s.latestId
            where ?2 = 0 or s.latestId < ?2
            order by s.latestId desc
            """)
    List<Summary> conversations(String playerId, long before, Pageable page);

    @Modifying
    @Query("""
            update PrivateChat c set c.read = true
            where c.recipientId = ?1 and c.senderId = ?2 and c.id <= ?3 and c.read = false
            """)
    int markRead(String playerId, String peerId, long through);
}
