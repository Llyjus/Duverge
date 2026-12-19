package com.duverge.userdata.entity;

import jakarta.persistence.Column;
import jakarta.persistence.Entity;
import jakarta.persistence.GeneratedValue;
import jakarta.persistence.GenerationType;
import jakarta.persistence.Id;
import jakarta.persistence.Table;
import jakarta.persistence.UniqueConstraint;

@Entity
@Table(name = "player_cosmetic", uniqueConstraints = @UniqueConstraint(
        name = "uk_player_cosmetic", columnNames = {"user_id", "kind", "cosmetic_id"}))
public class PlayerCosmetic {
    @Id
    @GeneratedValue(strategy = GenerationType.IDENTITY)
    private Long id;

    @Column(name = "user_id", nullable = false)
    private Long userId;

    @Column(length = 16, nullable = false)
    private String kind;

    @Column(name = "cosmetic_id", nullable = false)
    private int cosmeticId;

    @Column(name = "source_id", nullable = false)
    private String sourceId;

    @Column(name = "unlocked_at_unix_millis", nullable = false)
    private long unlockedAtUnixMillis;

    protected PlayerCosmetic() { }

    public PlayerCosmetic(Long userId, String kind, int cosmeticId, String sourceId) {
        this.userId = userId;
        this.kind = kind;
        this.cosmeticId = cosmeticId;
        this.sourceId = sourceId;
        this.unlockedAtUnixMillis = System.currentTimeMillis();
    }
}
