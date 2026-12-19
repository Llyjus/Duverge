package com.duverge.userdata.repository;

import java.util.Optional;

import org.springframework.data.jpa.repository.JpaRepository;

import com.duverge.userdata.entity.PlayerProgress;

public interface PlayerProgressRepository extends JpaRepository<PlayerProgress, Long> {
    Optional<PlayerProgress> findByUser_PlayerId(String playerId);
}
