package com.duverge.userdata.service;

import java.util.ArrayList;
import java.util.HashMap;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.stream.Collectors;

import org.springframework.stereotype.Service;

import com.duverge.userdata.internal.infra.LimitedDatabaseExecutor;
import com.duverge.userdata.repository.MatchHistoryRepository;
import com.duverge.userdata.repository.MatchHistoryRepository.Row;

@Service
public class MatchHistoryService {
    public record Member(String playerId, int teamId, int rank) { }
    public record History(String roomType, String gameMode, long endedAtUnix, int rank, int teamId,
            int winnerTeamId, List<Member> players) { }

    private final MatchHistoryRepository history;
    private final UserService users;
    private final LimitedDatabaseExecutor database;

    public MatchHistoryService(MatchHistoryRepository history, UserService users, LimitedDatabaseExecutor database) {
        this.history = history;
        this.users = users;
        this.database = database;
    }

    public int rankedPosition(String playerId) {
        if (playerId == null || !playerId.matches("[1-9][0-9]{11}")) {
            return 0;
        }
        return database.execute(() -> Math.toIntExact(history.rankedPosition(playerId).orElse(0L)));
    }

    public List<History> recent(String playerId, int offset, int limit) {
        if (offset < 0 || offset > 1_000_000 || limit < 1 || limit > 20) {
            throw new IllegalArgumentException("Invalid match history page");
        }
        return users.resolveAccountId(playerId)
                .map(account -> database.execute(() -> load(account, offset, limit)))
                .orElseGet(List::of);
    }

    private List<History> load(String account, int offset, int limit) {
        var rows = history.recent(account, offset, limit);
        if (rows.isEmpty()) {
            return List.of();
        }
        var accounts = rows.stream().map(Row::getAccountId).distinct().toList();
        var ids = new HashMap<String, String>();
        for (var identity : history.identities(accounts)) {
            var id = identity.getPlayerId();
            if (id == null) {
                id = users.resolvePlayerId(identity.getAccountId()).orElse(null);
            }
            ids.put(identity.getAccountId(), id);
        }

        var matches = rows.stream().collect(Collectors.groupingBy(Row::getResultId,
                LinkedHashMap::new, Collectors.toList()));
        var page = new ArrayList<History>();
        for (var match : matches.values()) {
            var first = match.getFirst();
            var players = match.stream().filter(row -> ids.get(row.getAccountId()) != null)
                    .map(row -> new Member(ids.get(row.getAccountId()), row.getTeamId(), row.getFinishRank()))
                    .toList();
            page.add(new History(first.getRoomType(), first.getGameMode(), first.getCompletedMillis() / 1000,
                    first.getOwnRank(), first.getOwnTeam(), first.getWinnerTeamId(), players));
        }
        return List.copyOf(page);
    }
}
