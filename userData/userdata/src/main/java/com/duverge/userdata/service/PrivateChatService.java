package com.duverge.userdata.service;

import java.nio.charset.StandardCharsets;
import java.util.List;
import java.util.Set;
import java.util.UUID;

import org.springframework.dao.DataIntegrityViolationException;
import org.springframework.data.domain.PageRequest;
import org.springframework.stereotype.Service;
import org.springframework.transaction.PlatformTransactionManager;
import org.springframework.transaction.support.TransactionTemplate;

import com.duverge.userdata.entity.PrivateChat;
import com.duverge.userdata.internal.infra.LimitedDatabaseExecutor;
import com.duverge.userdata.repository.PrivateChatRepository;
import com.duverge.userdata.repository.UserRepository;

@Service
public class PrivateChatService {
    public record Message(long cursor, String messageId, String senderId, String recipientId,
            String type, String content, long sentAtUnixMillis, boolean read) { }

    public record Conversation(String peerId, Message latest, long unreadCount) { }

    public record Inbox(List<Conversation> items, long totalUnreadCount) { }

    private static final Set<String> TYPES = Set.of("text", "emoji", "room_invite");
    private final PrivateChatRepository chats;
    private final UserRepository users;
    private final LimitedDatabaseExecutor database;
    private final TransactionTemplate transactions;

    public PrivateChatService(PrivateChatRepository chats, UserRepository users, LimitedDatabaseExecutor database,
            PlatformTransactionManager transactionManager) {
        this.chats = chats;
        this.users = users;
        this.database = database;
        this.transactions = new TransactionTemplate(transactionManager);
    }

    public Message save(String messageId, String senderId, String recipientId, String type,
            String content, long sentAtUnixMillis) {
        validatePair(senderId, recipientId);
        if (messageId == null || messageId.length() != 36 || type == null || !TYPES.contains(type)
                || content == null || content.isEmpty() || content.length() > 8192
                || content.getBytes(StandardCharsets.UTF_8).length > 8192 || sentAtUnixMillis <= 0) {
            throw new IllegalArgumentException("Invalid private message");
        }
        String id = UUID.fromString(messageId).toString();
        if (!id.equalsIgnoreCase(messageId)) {
            throw new IllegalArgumentException("Invalid message UUID");
        }
        return database.execute(() -> {
            try {
                return transactions.execute(status -> {
                    // Allocate the cursor only after locking both owners. No later
                    // message for either participant can commit ahead of this one.
                    lockPair(senderId, recipientId);
                    var prior = chats.findByMessageId(id);
                    if (prior.isPresent()) {
                        return replay(prior.get(), senderId, recipientId, type, content);
                    }
                    return message(chats.save(new PrivateChat(id, senderId, recipientId, type, content, sentAtUnixMillis)));
                });
            } catch (DataIntegrityViolationException failure) {
                // Disjoint pairs do not share locks but may collide on the global UUID.
                return replay(chats.findByMessageId(id).orElseThrow(() -> failure), senderId, recipientId, type, content);
            }
        });
    }

    public List<Message> history(String playerId, String peerId, long after, int limit) {
        validateId(playerId);
        if (!"".equals(peerId)) {
            validatePair(playerId, peerId);
        }
        var page = page(after, limit);
        return database.execute(() -> {
            requirePlayers(playerId, peerId);
            return chats.history(playerId, peerId, after, page)
                    .stream().map(PrivateChatService::message).toList();
        });
    }

    public List<Message> older(String playerId, String peerId, long before, int limit) {
        validatePair(playerId, peerId);
        var page = page(before, limit);
        return database.execute(() -> {
            requirePlayers(playerId, peerId);
            return chats.older(playerId, peerId, before, page)
                    .stream().map(PrivateChatService::message).toList();
        });
    }

    public Inbox conversations(String playerId, long before, int limit) {
        validateId(playerId);
        var page = page(before, limit);
        // Both the badge and the page must see the same MySQL snapshot.
        return database.execute(() -> transactions.execute(status -> {
            requirePlayers(playerId, "");
            var rows = chats.conversations(playerId, before, page).stream()
                    .map(row -> new Conversation(row.getPeerId(), message(row.getLatest()), row.getUnreadCount()))
                    .toList();
            return new Inbox(rows, chats.countByRecipientIdAndReadFalse(playerId));
        }));
    }

    private static PageRequest page(long cursor, int limit) {
        if (cursor < 0 || limit < 1 || limit > 101) {
            throw new IllegalArgumentException("Invalid history page");
        }
        return PageRequest.of(0, limit);
    }

    private void requirePlayers(String playerId, String peerId) {
        if (users.findAccountIdByPlayerId(playerId).isEmpty()
                || (!peerId.isEmpty() && users.findAccountIdByPlayerId(peerId).isEmpty())) {
            throw new IllegalArgumentException("Unknown player");
        }
    }

    public int markRead(String playerId, String peerId, long through) {
        validatePair(playerId, peerId);
        if (through < 0) {
            throw new IllegalArgumentException("Invalid read cursor");
        }
        return database.execute(() -> transactions.execute(status -> {
            lockPair(playerId, peerId);
            return chats.markRead(playerId, peerId, through);
        }));
    }

    private void lockPair(String left, String right) {
        boolean ordered = left.compareTo(right) < 0;
        if (users.lockByPlayerId(ordered ? left : right).isEmpty()
                || users.lockByPlayerId(ordered ? right : left).isEmpty()) {
            throw new IllegalArgumentException("Unknown player");
        }
    }

    private static Message replay(PrivateChat row, String sender, String recipient, String type, String content) {
        if (!row.getSenderId().equals(sender) || !row.getRecipientId().equals(recipient)
                || !row.getType().equals(type) || !row.getContent().equals(content)) {
            throw new IllegalStateException("Conflicting private message");
        }
        return message(row);
    }

    private static Message message(PrivateChat row) {
        return new Message(row.getId(), row.getMessageId(), row.getSenderId(), row.getRecipientId(),
                row.getType(), row.getContent(), row.getSentAtUnixMillis(), row.isRead());
    }

    private static void validatePair(String left, String right) {
        validateId(left);
        validateId(right);
        if (left.equals(right)) {
            throw new IllegalArgumentException("Private message requires two players");
        }
    }

    private static void validateId(String playerId) {
        if (playerId == null || !playerId.matches("[1-9][0-9]{11}")) {
            throw new IllegalArgumentException("Invalid player ID");
        }
    }
}
