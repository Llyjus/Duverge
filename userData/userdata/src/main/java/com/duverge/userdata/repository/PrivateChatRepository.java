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

    @Modifying
    @Query("""
            update PrivateChat c set c.read = true
            where c.recipientId = ?1 and c.senderId = ?2 and c.id <= ?3 and c.read = false
            """)
    int markRead(String playerId, String peerId, long through);
}
