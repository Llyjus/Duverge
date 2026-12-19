package com.duverge.userdata.entity;

import jakarta.persistence.Column;
import jakarta.persistence.Entity;
import jakarta.persistence.FetchType;
import jakarta.persistence.Id;
import jakarta.persistence.JoinColumn;
import jakarta.persistence.MapsId;
import jakarta.persistence.OneToOne;
import jakarta.persistence.Table;

@Entity
@Table(name = "wallet")
public class Wallet {
    @Id
    @Column(name = "user_id")
    private Long userId;

    @MapsId
    @OneToOne(fetch = FetchType.LAZY, optional = false)
    @JoinColumn(name = "user_id", nullable = false)
    private User user;

    @Column(nullable = false)
    private long gold;

    @Column(nullable = false)
    private long ore;

    protected Wallet() { }

    public Wallet(User user) {
        this.user = user;
    }

    public long getGold() { return gold; }
    public long getOre() { return ore; }

    public void change(long goldDelta, long oreDelta) {
        try {
            long nextGold = Math.addExact(gold, goldDelta);
            long nextOre = Math.addExact(ore, oreDelta);
            if (nextGold < 0 || nextOre < 0) {
                throw new IllegalStateException("Insufficient wallet balance");
            }
            gold = nextGold;
            ore = nextOre;
        } catch (ArithmeticException overflow) {
            throw new IllegalStateException("Wallet balance overflow", overflow);
        }
    }
}
