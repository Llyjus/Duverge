package com.duverge.userdata.service;

import java.util.Optional;

import org.springframework.stereotype.Service;
import org.springframework.transaction.PlatformTransactionManager;
import org.springframework.transaction.support.TransactionTemplate;

import com.duverge.userdata.entity.PlayerProgress;
import com.duverge.userdata.internal.infra.LimitedDatabaseExecutor;
import com.duverge.userdata.repository.PlayerProgressRepository;
import com.duverge.userdata.repository.UserRepository;

@Service
public class PlayerProgressService {
    private final PlayerProgressRepository progress;
    private final UserRepository users;
    private final LimitedDatabaseExecutor database;
    private final TransactionTemplate transactions;

    public PlayerProgressService(PlayerProgressRepository progress, UserRepository users,
            LimitedDatabaseExecutor database, PlatformTransactionManager transactionManager) {
        this.progress = progress;
        this.users = users;
        this.database = database;
        this.transactions = new TransactionTemplate(transactionManager);
    }

    public Optional<PlayerProgress> findByPlayerId(String playerId) {
        if (playerId == null || !playerId.matches("[1-9][0-9]{11}")) {
            return Optional.empty();
        }
        return database.execute(() -> progress.findByUser_PlayerId(playerId)
                .or(() -> initializeProgress(playerId)));
    }

    private Optional<PlayerProgress> initializeProgress(String playerId) {
        // Only first access locks the user. Recheck after locking so concurrent
        // readers cannot create two rows or overwrite an existing score.
        return transactions.execute(status -> {
            var owner = users.lockByPlayerId(playerId);
            return owner.map(user -> progress.findById(user.getId())
                    .orElseGet(() -> progress.save(new PlayerProgress(user))));
        });
    }
}
