package com.duverge.userdata.entity;

import java.util.UUID;

import jakarta.persistence.Column;
import jakarta.persistence.Entity;
import jakarta.persistence.GeneratedValue;
import jakarta.persistence.GenerationType;
import jakarta.persistence.Id;
import jakarta.persistence.Table;
import jakarta.persistence.UniqueConstraint;

@Entity
@Table(name = "player_mail", uniqueConstraints = {
        @UniqueConstraint(name = "uk_mail_id", columnNames = "mail_id"),
        @UniqueConstraint(name = "uk_mail_user_batch", columnNames = {"user_id", "batch_id"})
})
public class PlayerMail {
    @Id
    @GeneratedValue(strategy = GenerationType.IDENTITY)
    private Long id;

    @Column(name = "mail_id", length = 36, nullable = false)
    private String mailId;

    @Column(name = "user_id", nullable = false)
    private Long userId;

    @Column(name = "batch_id", nullable = false)
    private String batchId;

    @Column(nullable = false)
    private String title;

    @Column(nullable = false)
    private String sender;

    @Column(name = "sent_at_unix", nullable = false)
    private long sentAtUnix;

    @Column(nullable = false, columnDefinition = "LONGTEXT")
    private String body;

    @Column(name = "is_read", nullable = false)
    private boolean read;

    @Column(nullable = false)
    private boolean claimed;

    @Column(nullable = false)
    private boolean deleted;

    @Column(nullable = false)
    private long gold;

    @Column(nullable = false)
    private long ore;

    protected PlayerMail() { }

    public PlayerMail(Long userId, String batchId, String title, String sender, long sentAtUnix,
            String body, long gold, long ore) {
        this.mailId = UUID.randomUUID().toString();
        this.userId = userId;
        this.batchId = batchId;
        this.title = title;
        this.sender = sender;
        this.sentAtUnix = sentAtUnix;
        this.body = body;
        this.gold = gold;
        this.ore = ore;
    }

    public boolean matches(String title, String sender, long sentAtUnix, String body, long gold, long ore) {
        return this.title.equals(title) && this.sender.equals(sender) && this.sentAtUnix == sentAtUnix
                && this.body.equals(body) && this.gold == gold && this.ore == ore;
    }

    public boolean claimReward() {
        if (deleted || claimed || (gold == 0 && ore == 0)) {
            return false;
        }
        claimed = true;
        read = true;
        return true;
    }

    public String getMailId() { return mailId; }
    public String getTitle() { return title; }
    public String getSender() { return sender; }
    public long getSentAtUnix() { return sentAtUnix; }
    public String getBody() { return body; }
    public boolean isRead() { return read; }
    public boolean isClaimed() { return claimed; }
    public long getGold() { return gold; }
    public long getOre() { return ore; }
}
