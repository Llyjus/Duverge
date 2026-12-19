package com.duverge.userdata.service;

import java.util.Comparator;
import java.util.List;

import org.springframework.data.domain.PageRequest;
import org.springframework.scheduling.annotation.Scheduled;
import org.springframework.stereotype.Service;
import org.springframework.transaction.PlatformTransactionManager;
import org.springframework.transaction.support.TransactionTemplate;

import com.duverge.userdata.entity.MatchResult;
import com.duverge.userdata.entity.PlayerProgress;
import com.duverge.userdata.entity.ProgressEntry;
import com.duverge.userdata.internal.infra.LimitedDatabaseExecutor;
import com.duverge.userdata.repository.MatchResultRepository;
import com.duverge.userdata.repository.PlayerProgressRepository;
import com.duverge.userdata.repository.ProgressEntryRepository;
import com.duverge.userdata.repository.UserRepository;
import com.duverge.userdata.service.ProgressRules.Award;

import tools.jackson.databind.json.JsonMapper;

@Service
public class ProgressSettlementService {
    private static final JsonMapper JSON = JsonMapper.builder().build();
    private final MatchResultRepository matches;
    private final PlayerProgressRepository progress;
    private final ProgressEntryRepository entries;
    private final UserRepository users;
    private final ProgressRules rules;
    private final List<ProgressAdjustment> adjustments;
    private final LimitedDatabaseExecutor database;
    private final TransactionTemplate transactions;
    private long cursor;

    public ProgressSettlementService(MatchResultRepository matches, PlayerProgressRepository progress,
            ProgressEntryRepository entries, UserRepository users, ProgressRules rules,
            List<ProgressAdjustment> adjustments, LimitedDatabaseExecutor database,
            PlatformTransactionManager transactionManager) {
        this.matches = matches;
        this.progress = progress;
        this.entries = entries;
        this.users = users;
        this.rules = rules;
        this.adjustments = adjustments;
        this.database = database;
        this.transactions = new TransactionTemplate(transactionManager);
    }

    // The durable result is the work queue. A missing rule or account leaves the entire match pending.
    @Scheduled(fixedDelayString = "${userdata.progress.poll-ms:2000}")
    public void processPending() {
        if (!rules.enabled()) {
            return;
        }
        var pending = database.execute(() -> matches.pendingAfter(cursor, PageRequest.of(0, 50)));
        for (long id : pending) {
            cursor = id;
            settle(id);
        }
        if (pending.size() < 50) {
            cursor = 0;
        }
    }

    public boolean settle(long id) {
        return database.execute(() -> transactions.execute(status -> {
            var match = matches.lockById(id).orElseThrow();
            if (entries.existsByCompletionId(match.getCompletionId())) {
                return false;
            }
            var duration = JSON.readTree(match.getSettlementJson()).path("duration_ms");
            if (!duration.isIntegralNumber() || !duration.canConvertToLong() || duration.asLong() < 0) {
                return false;
            }
            long millis = duration.asLong();
            // Always lock in the same order, independent of final standings.
            var players = match.getPlayers().stream()
                    .sorted(Comparator.comparing(MatchResult.Player::accountId)).toList();
            for (var player : players) {
                var base = rules.award(match.getRoomType(), match.getGameMode(), player.rank(), millis);
                var owner = users.lockByAccountId(player.accountId());
                if (base.isEmpty() || owner.isEmpty()) {
                    status.setRollbackOnly();
                    return false;
                }
                var user = owner.get();
                var row = progress.lockById(user.getId())
                        .orElseGet(() -> progress.save(new PlayerProgress(user)));
                var context = new ProgressAdjustment.Context(match.getCompletionId(), player.accountId(),
                        match.getRoomType(), match.getGameMode(), player.rank(), millis, match.getCompletedAtUnixMillis());
                Award award = base.get();
                for (var adjustment : adjustments) {
                    award = adjustment.adjust(context, award);
                }
                apply(row, user.getId(), context, award);
            }
            return true;
        }));
    }

    private void apply(PlayerProgress row, Long userId, ProgressAdjustment.Context context, Award award) {
        boolean league = "league".equals(context.roomType());
        int ranked = "ranked".equals(context.roomType()) ? award.rankedPoints() : 0;
        int solo = league && "solo".equals(context.gameMode()) ? award.soloLeaguePoints() : 0;
        int duo = league && "duo".equals(context.gameMode()) ? award.duoLeaguePoints() : 0;
        int oldRanked = row.getRankedPoints();
        int oldSolo = row.getSoloLeaguePoints();
        int oldDuo = row.getDuoLeaguePoints();
        row.addProgress(award.experience(), ranked, solo, duo);
        var next = rules.nextLevel(row.getLevel());
        while (next.isPresent() && row.getExperience() >= next.getAsInt()) {
            row.levelUp(next.getAsInt());
            next = rules.nextLevel(row.getLevel());
        }
        entries.save(new ProgressEntry(context.completionId(), userId, award.experience(),
                row.getRankedPoints() - oldRanked, row.getSoloLeaguePoints() - oldSolo,
                row.getDuoLeaguePoints() - oldDuo));
    }
}
