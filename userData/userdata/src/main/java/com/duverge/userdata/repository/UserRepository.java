package com.duverge.userdata.repository;

import java.util.Optional;

import org.springframework.data.jpa.repository.JpaRepository;
import org.springframework.data.jpa.repository.Lock;
import org.springframework.data.jpa.repository.Modifying;
import org.springframework.data.jpa.repository.Query;

import com.duverge.userdata.entity.User;

import jakarta.persistence.LockModeType;

public interface UserRepository extends JpaRepository<User, Long> {
    User findByAccountId(String accountId);

    @Lock(LockModeType.PESSIMISTIC_WRITE)
    @Query("select u from User u where u.playerId = ?1")
    Optional<User> lockByPlayerId(String playerId);

    interface Identity {
        Long getId();
        String getPlayerId();
    }

    Optional<Identity> findIdentityByAccountId(String accountId);

    @Query("select u.accountId from User u where u.playerId = ?1")
    Optional<String> findAccountIdByPlayerId(String playerId);

    @Modifying
    @Query("update User u set u.playerId = ?2 where u.id = ?1 and u.playerId is null")
    int assignPlayerIdIfAbsent(Long id, String playerId);

    @Lock(LockModeType.PESSIMISTIC_WRITE)
    @Query("select u from User u where u.accountId = ?1")
    Optional<User> lockByAccountId(String accountId);
}
