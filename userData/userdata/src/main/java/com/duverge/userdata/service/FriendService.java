package com.duverge.userdata.service;

import java.util.List;
import java.util.Set;

import org.springframework.stereotype.Service;
import org.springframework.transaction.PlatformTransactionManager;
import org.springframework.transaction.support.TransactionTemplate;

import com.duverge.userdata.entity.Friendship;
import com.duverge.userdata.internal.infra.LimitedDatabaseExecutor;
import com.duverge.userdata.repository.FriendshipRepository;
import com.duverge.userdata.repository.UserRepository;

@Service
public class FriendService {
    private static final Set<String> KINDS = Set.of("friends", "incoming", "outgoing");
    private static final Set<String> ACTIONS = Set.of("apply", "accept", "reject", "remove");

    private final FriendshipRepository friendships;
    private final UserRepository users;
    private final LimitedDatabaseExecutor database;
    private final TransactionTemplate transactions;

    public FriendService(FriendshipRepository friendships, UserRepository users,
            LimitedDatabaseExecutor database, PlatformTransactionManager transactionManager) {
        this.friendships = friendships;
        this.users = users;
        this.database = database;
        this.transactions = new TransactionTemplate(transactionManager);
    }

    public List<String> list(String playerId, String kind, int offset, int limit) {
        validateId(playerId);
        if (kind == null || !KINDS.contains(kind) || offset < 0 || offset > 1_000_000 || limit < 1 || limit > 20) {
            throw new IllegalArgumentException("Invalid friend list");
        }
        return database.execute(() -> {
            if (users.findAccountIdByPlayerId(playerId).isEmpty()) {
                throw new IllegalArgumentException("Unknown player");
            }
            return friendships.list(playerId, kind, offset, limit);
        });
    }

    public void change(String playerId, String targetId, String action) {
        validateId(playerId);
        validateId(targetId);
        if (playerId.equals(targetId) || action == null || !ACTIONS.contains(action)) {
            throw new IllegalArgumentException("Invalid friend action");
        }
        database.execute(() -> transactions.execute(status -> {
            // Lock in public ID order even when no friendship row exists yet.
            boolean first = playerId.compareTo(targetId) < 0;
            long a = lock(first ? playerId : targetId);
            long b = lock(first ? targetId : playerId);
            long actor = first ? a : b;
            var pair = friendships.findByLowUserIdAndHighUserId(Math.min(a, b), Math.max(a, b));
            if ("apply".equals(action)) {
                if (pair.isPresent()) {
                    throw new IllegalStateException("Already friends or request pending");
                }
                friendships.save(new Friendship(actor, first ? b : a));
                return null;
            }
            var relationship = pair.orElseThrow(() -> new IllegalStateException("No relationship"));
            switch (action) {
                case "accept" -> relationship.accept(actor);
                case "reject" -> {
                    if (!relationship.pendingFor(actor)) {
                        throw new IllegalStateException("No incoming request");
                    }
                    friendships.delete(relationship);
                }
                case "remove" -> {
                    if (!relationship.isAccepted()) {
                        throw new IllegalStateException("Not friends");
                    }
                    friendships.delete(relationship);
                }
            }
            return null;
        }));
    }

    private long lock(String playerId) {
        return users.lockByPlayerId(playerId).orElseThrow(() -> new IllegalArgumentException("Unknown player")).getId();
    }

    private static void validateId(String playerId) {
        if (playerId == null || !playerId.matches("[1-9][0-9]{11}")) {
            throw new IllegalArgumentException("Invalid player ID");
        }
    }
}
