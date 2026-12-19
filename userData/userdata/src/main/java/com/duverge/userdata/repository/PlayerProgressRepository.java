package com.duverge.userdata.repository;

import java.util.Optional;

import org.springframework.data.jpa.repository.JpaRepository;
import org.springframework.data.jpa.repository.Lock;
import org.springframework.data.jpa.repository.Query;

import jakarta.persistence.LockModeType;

import com.duverge.userdata.entity.PlayerProgress;

public interface PlayerProgressRepository extends JpaRepository<PlayerProgress, Long> {
    Optional<PlayerProgress> findByUser_PlayerId(String playerId);

    @Lock(LockModeType.PESSIMISTIC_WRITE)
    @Query("select m from PlayerProgress m where m.userId = ?1")
    Optional<PlayerProgress> lockById(Long id);
}
