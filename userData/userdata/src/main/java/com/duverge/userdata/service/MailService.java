package com.duverge.userdata.service;

import java.util.ArrayList;
import java.util.HashSet;
import java.util.List;

import org.springframework.stereotype.Service;
import org.springframework.transaction.PlatformTransactionManager;
import org.springframework.transaction.support.TransactionTemplate;

import com.duverge.userdata.entity.PlayerMail;
import com.duverge.userdata.internal.infra.LimitedDatabaseExecutor;
import com.duverge.userdata.repository.MailRepository;
import com.duverge.userdata.repository.UserRepository;

@Service
public class MailService {
    public record Letter(String mailId, String title, String sender, long sentAtUnix, String body,
            boolean read, boolean claimed, long gold, long ore) { }

    public record Claim(List<String> mailIds, long gold, long ore, long balanceGold, long balanceOre) { }

    private final WalletService wallets;
    private final MailRepository mail;
    private final UserRepository users;
    private final LimitedDatabaseExecutor database;
    private final TransactionTemplate transactions;

    public MailService(MailRepository mail, UserRepository users, WalletService wallets,
            LimitedDatabaseExecutor database,
            PlatformTransactionManager transactionManager) {
        this.mail = mail;
        this.wallets = wallets;
        this.users = users;
        this.database = database;
        this.transactions = new TransactionTemplate(transactionManager);
    }

    public List<Letter> list(String playerId, boolean unreadOnly, int offset, int limit) {
        validatePlayer(playerId);
        if (offset < 0 || offset > 1_000_000 || limit < 1 || limit > 100) {
            throw new IllegalArgumentException("Invalid mailbox page");
        }
        return database.execute(() -> {
            var rows = mail.list(playerId, unreadOnly, offset, limit);
            if (rows.isEmpty() && users.findAccountIdByPlayerId(playerId).isEmpty()) {
                throw new IllegalArgumentException("Unknown player");
            }
            return rows.stream().map(row -> new Letter(row.getMailId(), row.getTitle(), row.getSender(),
                    row.getSentAtUnix(), row.getBody(), row.isRead(), row.isClaimed(), row.getGold(), row.getOre()))
                    .toList();
        });
    }

    public int markRead(String playerId, List<String> mailIds, boolean all) {
        validateSelection(playerId, mailIds, all);
        return database.execute(() -> transactions.execute(status -> {
            Long owner = lockOwner(playerId);
            if (all) {
                return mail.markAllRead(owner);
            }
            lockSelected(owner, mailIds);
            return mail.markSelectedRead(owner, mailIds);
        }));
    }

    public Claim claim(String playerId, List<String> mailIds, boolean all) {
        validateSelection(playerId, mailIds, all);
        return database.execute(() -> transactions.execute(status -> {
            Long owner = lockOwner(playerId);
            var rows = all ? mail.lockClaimable(owner) : lockSelected(owner, mailIds);
            var claimed = new ArrayList<String>();
            long gold = 0;
            long ore = 0;
            for (var row : rows) {
                if (!row.claimReward()) {
                    continue;
                }
                wallets.change(playerId, "mail:" + row.getMailId(), row.getGold(), row.getOre());
                claimed.add(row.getMailId());
                gold = Math.addExact(gold, row.getGold());
                ore = Math.addExact(ore, row.getOre());
            }
            var balance = wallets.balance(playerId);
            return new Claim(List.copyOf(claimed), gold, ore, balance.gold(), balance.ore());
        }));
    }

    public int deleteRead(String playerId, List<String> mailIds, boolean all) {
        validateSelection(playerId, mailIds, all);
        return database.execute(() -> transactions.execute(status -> {
            Long owner = lockOwner(playerId);
            if (all) {
                return mail.deleteAllRead(owner);
            }
            lockSelected(owner, mailIds);
            return mail.deleteSelectedRead(owner, mailIds);
        }));
    }

    private List<PlayerMail> lockSelected(Long owner, List<String> mailIds) {
        var rows = mail.lockSelected(owner, mailIds);
        if (rows.size() != mailIds.size()) {
            throw new IllegalArgumentException("Unknown mail");
        }
        return rows;
    }

    private static void validateSelection(String playerId, List<String> mailIds, boolean all) {
        validatePlayer(playerId);
        if (mailIds == null || all != mailIds.isEmpty() || mailIds.size() > 100
                || mailIds.stream().anyMatch(id -> id == null || id.isBlank() || id.length() > 36)
                || new HashSet<>(mailIds).size() != mailIds.size()) {
            throw new IllegalArgumentException("Invalid mail selection");
        }
    }

    public String deliver(String playerId, String batchId, String title, String sender,
            long sentAtUnix, String body, long gold, long ore) {
        validatePlayer(playerId);
        if (!validField(batchId) || !validField(title) || !validField(sender) || sentAtUnix <= 0
                || body == null || body.length() > 8192 || gold < 0 || ore < 0) {
            throw new IllegalArgumentException("Invalid mail delivery");
        }
        return database.execute(() -> transactions.execute(status -> {
            Long owner = lockOwner(playerId);
            var prior = mail.findByUserIdAndBatchId(owner, batchId);
            if (prior.isPresent()) {
                var row = prior.get();
                if (!row.matches(title, sender, sentAtUnix, body, gold, ore)) {
                    throw new IllegalStateException("Conflicting mail delivery");
                }
                return row.getMailId();
            }
            return mail.save(new PlayerMail(owner, batchId, title, sender, sentAtUnix, body, gold, ore)).getMailId();
        }));
    }

    // Mail operations always acquire the same owner lock used by WalletService first.
    private Long lockOwner(String playerId) {
        return users.lockByPlayerId(playerId).orElseThrow(() -> new IllegalArgumentException("Unknown player")).getId();
    }

    private static void validatePlayer(String playerId) {
        if (playerId == null || !playerId.matches("[1-9][0-9]{11}")) {
            throw new IllegalArgumentException("Invalid player ID");
        }
    }

    private static boolean validField(String value) {
        return value != null && !value.isBlank() && value.length() <= 255;
    }
}
