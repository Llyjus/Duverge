package com.duverge.userdata.entity;

import jakarta.persistence.CheckConstraint;
import jakarta.persistence.Column;
import jakarta.persistence.Embeddable;
import jakarta.persistence.EmbeddedId;
import jakarta.persistence.Entity;
import jakarta.persistence.FetchType;
import jakarta.persistence.JoinColumn;
import jakarta.persistence.ManyToOne;
import jakarta.persistence.MapsId;
import jakarta.persistence.Table;

@Entity
@Table(name = "player_item", check = @CheckConstraint(
        name = "ck_player_item_quantity", constraint = "quantity >= 0"))
public class PlayerItem {
    @Embeddable
    public record Key(@Column(name = "user_id") Long userId,
            @Column(name = "item_id", length = 128) String itemId) { }

    @EmbeddedId
    private Key id;

    @MapsId("userId")
    @ManyToOne(fetch = FetchType.LAZY, optional = false)
    @JoinColumn(name = "user_id", nullable = false)
    private User user;

    @MapsId("itemId")
    @ManyToOne(fetch = FetchType.LAZY, optional = false)
    @JoinColumn(name = "item_id", nullable = false)
    private ItemCatalog item;

    @Column(nullable = false)
    private long quantity;

    protected PlayerItem() { }
}
