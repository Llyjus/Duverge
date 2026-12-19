package com.duverge.userdata.repository;

import java.util.Optional;

import org.springframework.data.jpa.repository.JpaRepository;
import org.springframework.data.jpa.repository.Lock;

import com.duverge.userdata.entity.WalletEntry;

import jakarta.persistence.LockModeType;

public interface WalletEntryRepository extends JpaRepository<WalletEntry, Long> {
    @Lock(LockModeType.PESSIMISTIC_WRITE)
    Optional<WalletEntry> findByUserIdAndSourceId(Long userId, String sourceId);
}
