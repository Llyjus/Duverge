package com.duverge.userdata.entity;

import jakarta.persistence.Column;
import jakarta.persistence.Entity;
import jakarta.persistence.GeneratedValue;
import jakarta.persistence.GenerationType;
import jakarta.persistence.Id;
import jakarta.persistence.Table;
import jakarta.persistence.UniqueConstraint;

@Entity
@Table(name = "progress_entry", uniqueConstraints = @UniqueConstraint(
        name = "uk_progress_match_user", columnNames = {"completion_id", "user_id"}))
public class ProgressEntry {
    @Id
    @GeneratedValue(strategy = GenerationType.IDENTITY)
    private Long id;

    @Column(name = "completion_id", nullable = false)
    private String completionId;

    @Column(name = "user_id", nullable = false)
    private Long userId;

    @Column(nullable = false)
    private int experience;

    @Column(name = "ranked_delta", nullable = false)
    private int rankedDelta;

    @Column(name = "solo_league_delta", nullable = false)
    private int soloLeagueDelta;

    @Column(name = "duo_league_delta", nullable = false)
    private int duoLeagueDelta;

    protected ProgressEntry() { }

    public ProgressEntry(String completionId, Long userId, int experience,
            int rankedDelta, int soloLeagueDelta, int duoLeagueDelta) {
        this.completionId = completionId;
        this.userId = userId;
        this.experience = experience;
        this.rankedDelta = rankedDelta;
        this.soloLeagueDelta = soloLeagueDelta;
        this.duoLeagueDelta = duoLeagueDelta;
    }
}
