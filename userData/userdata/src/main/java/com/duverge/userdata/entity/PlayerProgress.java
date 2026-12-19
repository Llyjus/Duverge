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
@Table(name = "player_progress")
public class PlayerProgress {
    @Id
    @Column(name = "user_id")
    private Long userId;

    @MapsId
    @OneToOne(fetch = FetchType.LAZY, optional = false)
    @JoinColumn(name = "user_id", nullable = false)
    private User user;

    @Column(name = "player_level", nullable = false)
    private int level = 1;

    @Column(nullable = false)
    private int experience;

    @Column(name = "ranked_points", nullable = false)
    private int rankedPoints;

    @Column(name = "solo_league_points", nullable = false)
    private int soloLeaguePoints;

    @Column(name = "duo_league_points", nullable = false)
    private int duoLeaguePoints;

    protected PlayerProgress() { }

    public PlayerProgress(User user) {
        this.user = user;
    }

    public int getLevel() {
        return level;
    }

    public int getExperience() {
        return experience;
    }

    public int getRankedPoints() {
        return rankedPoints;
    }

    public int getSoloLeaguePoints() {
        return soloLeaguePoints;
    }

    public int getDuoLeaguePoints() {
        return duoLeaguePoints;
    }
}
