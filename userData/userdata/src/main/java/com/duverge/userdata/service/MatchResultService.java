package com.duverge.userdata.service;

import java.util.HashSet;
import java.util.List;
import java.util.Set;

import org.springframework.dao.DataIntegrityViolationException;
import org.springframework.stereotype.Service;
import org.springframework.transaction.PlatformTransactionManager;
import org.springframework.transaction.support.TransactionTemplate;

import com.duverge.userdata.entity.MatchResult;
import com.duverge.userdata.entity.MatchResult.Player;
import com.duverge.userdata.internal.infra.LimitedDatabaseExecutor;
import com.duverge.userdata.repository.MatchResultRepository;

import tools.jackson.core.JacksonException;
import tools.jackson.databind.DeserializationFeature;
import tools.jackson.databind.json.JsonMapper;

@Service
public class MatchResultService {
    public record Participant(String accountId, int teamId, int rank) { }

    public static class ConflictException extends RuntimeException {
        public ConflictException() {
            super("Match result conflicts with an existing completion or instance");
        }
    }

    private static final JsonMapper JSON = JsonMapper.builder()
            .enable(DeserializationFeature.FAIL_ON_TRAILING_TOKENS).build();
    private final MatchResultRepository results;
    private final LimitedDatabaseExecutor database;
    private final TransactionTemplate transactions;

    public MatchResultService(MatchResultRepository results, LimitedDatabaseExecutor database,
            PlatformTransactionManager transactionManager) {
        this.results = results;
        this.database = database;
        this.transactions = new TransactionTemplate(transactionManager);
    }

    public void record(String completionId, String instanceId, String roomId, String roomType,
            String gameMode, long completedAtUnixMillis, int winnerTeamId, String settlementJson,
            List<Participant> players) {
        if (!validId(completionId) || !validId(instanceId) || !validId(roomId)
                || roomType == null || !Set.of("custom", "match", "ranked", "league").contains(roomType)
                || completedAtUnixMillis <= 0 || settlementJson == null || settlementJson.isBlank()) {
            throw new IllegalArgumentException("Invalid match result");
        }
        try {
            if (!JSON.readTree(settlementJson).isObject()) {
                throw new IllegalArgumentException("Expected settlement object");
            }
        } catch (JacksonException invalid) {
            throw new IllegalArgumentException("Invalid settlement JSON", invalid);
        }
        var result = new MatchResult(completionId, instanceId, roomId, roomType, gameMode,
                completedAtUnixMillis, winnerTeamId, settlementJson, validate(gameMode, winnerTeamId, players));
        database.execute(() -> {
            try {
                transactions.executeWithoutResult(status -> {
                    if (!replayed(completionId, instanceId, result)) {
                        results.saveAndFlush(result);
                    }
                });
            } catch (DataIntegrityViolationException failure) {
                // A concurrent insert can win after our read. Recheck after rollback.
                transactions.executeWithoutResult(status -> {
                    if (!replayed(completionId, instanceId, result)) {
                        throw failure;
                    }
                });
            }
            return null;
        });
    }

    private boolean replayed(String completionId, String instanceId, MatchResult result) {
        var existing = results.findByCompletionIdOrInstanceId(completionId, instanceId);
        if (existing.isEmpty()) {
            return false;
        }
        if (existing.size() != 1 || !existing.getFirst().sameResult(result)) {
            throw new ConflictException();
        }
        return true;
    }

    private static boolean validId(String id) {
        return id != null && !id.isBlank() && id.length() <= 255 && id.equals(id.strip());
    }

    private static Set<Player> validate(String mode, int winner, List<Participant> players) {
        boolean duo = "duo".equals(mode);
        if ((!duo && !"solo".equals(mode)) || players == null || players.size() < 2
                || players.size() > 4 || (duo && players.size() != 4)) {
            throw new IllegalArgumentException("Invalid mode or player count");
        }
        int teams = duo ? 2 : players.size();
        int[] sizes = new int[teams + 1];
        int[] ranks = new int[teams + 1];
        var accounts = new HashSet<String>();
        var entries = new HashSet<Player>();
        for (var player : players) {
            if (player == null || !validId(player.accountId()) || !accounts.add(player.accountId())
                    || player.teamId() < 1 || player.teamId() > teams || player.rank() < 1 || player.rank() > teams
                    || (player.teamId() == winner) != (player.rank() == 1)
                    || ++sizes[player.teamId()] > (duo ? 2 : 1) || ++ranks[player.rank()] > (duo ? 2 : 1)) {
                throw new IllegalArgumentException("Invalid participant");
            }
            entries.add(new Player(player.accountId(), player.teamId(), player.rank()));
        }
        return entries;
    }
}
