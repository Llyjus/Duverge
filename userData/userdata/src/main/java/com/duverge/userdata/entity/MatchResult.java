package com.duverge.userdata.entity;

import java.util.HashSet;
import java.util.Set;

import jakarta.persistence.CollectionTable;
import jakarta.persistence.Column;
import jakarta.persistence.ElementCollection;
import jakarta.persistence.Embeddable;
import jakarta.persistence.Entity;
import jakarta.persistence.GeneratedValue;
import jakarta.persistence.GenerationType;
import jakarta.persistence.Id;
import jakarta.persistence.JoinColumn;
import jakarta.persistence.Table;
import jakarta.persistence.UniqueConstraint;

@Entity
@Table(name = "match_result")
public class MatchResult {
    @Embeddable
    public record Player(@Column(name = "account_id", nullable = false) String accountId,
            @Column(name = "team_id", nullable = false) int teamId,
            @Column(name = "finish_rank", nullable = false) int rank) { }

    @Id
    @GeneratedValue(strategy = GenerationType.IDENTITY)
    private Long id;

    @Column(name = "completion_id", nullable = false, unique = true)
    private String completionId;

    @Column(name = "instance_id", nullable = false, unique = true)
    private String instanceId;

    @Column(name = "room_id", nullable = false)
    private String roomId;

    @Column(name = "room_type", length = 16, nullable = false)
    private String roomType;

    @Column(name = "game_mode", length = 16, nullable = false)
    private String gameMode;

    @Column(name = "completed_at_unix_millis", nullable = false)
    private long completedAtUnixMillis;

    @Column(name = "winner_team_id", nullable = false)
    private int winnerTeamId;

    @Column(name = "settlement_json", columnDefinition = "LONGTEXT", nullable = false)
    private String settlementJson;

    @ElementCollection
    @CollectionTable(name = "match_participant", joinColumns = @JoinColumn(name = "result_id"),
            uniqueConstraints = @UniqueConstraint(columnNames = {"result_id", "account_id"}))
    private Set<Player> players = new HashSet<>();

    protected MatchResult() { }

    public MatchResult(String completionId, String instanceId, String roomId, String roomType,
            String gameMode, long completedAtUnixMillis, int winnerTeamId, String settlementJson,
            Set<Player> players) {
        this.completionId = completionId;
        this.instanceId = instanceId;
        this.roomId = roomId;
        this.roomType = roomType;
        this.gameMode = gameMode;
        this.completedAtUnixMillis = completedAtUnixMillis;
        this.winnerTeamId = winnerTeamId;
        this.settlementJson = settlementJson;
        this.players.addAll(players);
    }

    public boolean sameResult(MatchResult other) {
        return completionId.equals(other.completionId) && instanceId.equals(other.instanceId)
                && roomId.equals(other.roomId) && roomType.equals(other.roomType)
                && gameMode.equals(other.gameMode) && completedAtUnixMillis == other.completedAtUnixMillis
                && winnerTeamId == other.winnerTeamId && settlementJson.equals(other.settlementJson)
                && players.equals(other.players);
    }

    public String getCompletionId() { return completionId; }
    public String getRoomType() { return roomType; }
    public String getGameMode() { return gameMode; }
    public String getSettlementJson() { return settlementJson; }
    public long getCompletedAtUnixMillis() { return completedAtUnixMillis; }
    public Set<Player> getPlayers() { return Set.copyOf(players); }
}
