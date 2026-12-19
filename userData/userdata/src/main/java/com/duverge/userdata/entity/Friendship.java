package com.duverge.userdata.entity;

import jakarta.persistence.Column;
import jakarta.persistence.Entity;
import jakarta.persistence.GeneratedValue;
import jakarta.persistence.GenerationType;
import jakarta.persistence.Id;
import jakarta.persistence.Table;
import jakarta.persistence.UniqueConstraint;

@Entity
@Table(name = "friendship", uniqueConstraints = @UniqueConstraint(
        name = "uk_friendship_pair", columnNames = {"low_user_id", "high_user_id"}))
public class Friendship {
    @Id
    @GeneratedValue(strategy = GenerationType.IDENTITY)
    private Long id;

    @Column(name = "low_user_id", nullable = false)
    private long lowUserId;

    @Column(name = "high_user_id", nullable = false)
    private long highUserId;

    @Column(name = "requested_by_low", nullable = false)
    private boolean requestedByLow;

    @Column(nullable = false)
    private boolean accepted;

    protected Friendship() { }

    public Friendship(long requester, long recipient) {
        if (requester == recipient) {
            throw new IllegalArgumentException("Cannot request yourself");
        }
        lowUserId = Math.min(requester, recipient);
        highUserId = Math.max(requester, recipient);
        requestedByLow = requester == lowUserId;
    }

    public boolean pendingFor(long userId) {
        return !accepted && userId == (requestedByLow ? highUserId : lowUserId);
    }

    public boolean isAccepted() {
        return accepted;
    }

    public void accept(long userId) {
        if (!pendingFor(userId)) {
            throw new IllegalStateException("No incoming request");
        }
        accepted = true;
    }
}
