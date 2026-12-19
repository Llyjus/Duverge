package com.duverge.userdata.repository;

import java.util.Optional;

import org.springframework.data.jpa.repository.JpaRepository;
import org.springframework.data.jpa.repository.Lock;
import org.springframework.data.jpa.repository.Query;

import com.duverge.userdata.entity.Wallet;

import jakarta.persistence.LockModeType;

public interface WalletRepository extends JpaRepository<Wallet, Long> {
    interface Amounts {
        long getGold();
        long getOre();
    }

    @Query("""
            select coalesce(w.gold, 0L) as gold, coalesce(w.ore, 0L) as ore
            from User u left join Wallet w on w.userId = u.id where u.playerId = ?1
            """)
    Optional<Amounts> balance(String playerId);

    @Lock(LockModeType.PESSIMISTIC_WRITE)
    @Query("select w from Wallet w where w.userId = ?1")
    Optional<Wallet> lockById(Long userId);
}
