package com.duverge.userdata.entity;

import jakarta.persistence.Column;
import jakarta.persistence.Entity;
import jakarta.persistence.GeneratedValue;
import jakarta.persistence.GenerationType;
import jakarta.persistence.Id;
import jakarta.persistence.Table;
import jakarta.persistence.UniqueConstraint;

@Entity
@Table(name = "wallet_entry", uniqueConstraints = @UniqueConstraint(
        name = "uk_wallet_user_source", columnNames = {"user_id", "source_id"}))
public class WalletEntry {
    @Id
    @GeneratedValue(strategy = GenerationType.IDENTITY)
    private Long id;

    @Column(name = "user_id", nullable = false)
    private Long userId;

    @Column(name = "source_id", nullable = false)
    private String sourceId;

    @Column(name = "gold_delta", nullable = false)
    private long goldDelta;

    @Column(name = "ore_delta", nullable = false)
    private long oreDelta;

    @Column(name = "gold_after", nullable = false)
    private long goldAfter;

    @Column(name = "ore_after", nullable = false)
    private long oreAfter;

    protected WalletEntry() { }

    public WalletEntry(Long userId, String sourceId, long goldDelta, long oreDelta, Wallet wallet) {
        this.userId = userId;
        this.sourceId = sourceId;
        this.goldDelta = goldDelta;
        this.oreDelta = oreDelta;
        this.goldAfter = wallet.getGold();
        this.oreAfter = wallet.getOre();
    }

    public boolean matches(long goldDelta, long oreDelta) {
        return this.goldDelta == goldDelta && this.oreDelta == oreDelta;
    }

    public long getGoldAfter() { return goldAfter; }
    public long getOreAfter() { return oreAfter; }
}
