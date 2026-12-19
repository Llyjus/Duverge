package com.duverge.userdata.entity;

import jakarta.persistence.CheckConstraint;
import jakarta.persistence.Column;
import jakarta.persistence.Entity;
import jakarta.persistence.Id;
import jakarta.persistence.Table;

@Entity
@Table(name = "item_catalog", check = @CheckConstraint(
        name = "ck_item_catalog_rarity", constraint = "rarity between 0 and 3"))
public class ItemCatalog {
    @Id
    @Column(name = "item_id", length = 128)
    private String itemId;

    @Column(nullable = false)
    private String name;

    @Column(nullable = false, length = 2048)
    private String description;

    @Column(name = "icon_key", nullable = false)
    private String iconKey;

    @Column(nullable = false)
    private int rarity;

    protected ItemCatalog() { }
}
