package com.duverge.userdata.entity;

import jakarta.persistence.Column;
import jakarta.persistence.Entity;
import jakarta.persistence.GeneratedValue;
import jakarta.persistence.GenerationType;
import jakarta.persistence.Id;
import jakarta.persistence.Table;
import jakarta.persistence.UniqueConstraint;

@Entity
@Table(name = "private_chat", uniqueConstraints = @UniqueConstraint(
        name = "uk_private_chat_message", columnNames = "message_id"))
public class PrivateChat {
    @Id
    @GeneratedValue(strategy = GenerationType.IDENTITY)
    private Long id;

    @Column(name = "message_id", length = 36, nullable = false)
    private String messageId;

    @Column(name = "sender_id", length = 12, nullable = false)
    private String senderId;

    @Column(name = "recipient_id", length = 12, nullable = false)
    private String recipientId;

    @Column(name = "message_type", length = 16, nullable = false)
    private String type;

    @Column(columnDefinition = "TEXT", nullable = false)
    private String content;

    @Column(name = "sent_at_unix_millis", nullable = false)
    private long sentAtUnixMillis;

    @Column(name = "is_read", nullable = false)
    private boolean read;

    protected PrivateChat() { }

    public PrivateChat(String messageId, String senderId, String recipientId, String type,
            String content, long sentAtUnixMillis) {
        this.messageId = messageId;
        this.senderId = senderId;
        this.recipientId = recipientId;
        this.type = type;
        this.content = content;
        this.sentAtUnixMillis = sentAtUnixMillis;
    }

    public long getId() { return id; }
    public String getMessageId() { return messageId; }
    public String getSenderId() { return senderId; }
    public String getRecipientId() { return recipientId; }
    public String getType() { return type; }
    public String getContent() { return content; }
    public long getSentAtUnixMillis() { return sentAtUnixMillis; }
    public boolean isRead() { return read; }
}
