package com.duverge.userdata.service;

import java.util.Arrays;
import java.util.Optional;
import java.util.OptionalInt;

import org.springframework.beans.factory.annotation.Value;
import org.springframework.stereotype.Component;

@Component
public class ProgressRules {
    public record Award(int experience, int rankedPoints, int soloLeaguePoints, int duoLeaguePoints) { }

    private final boolean enabled;
    private final int[] experience;
    private final int[] duoExperience;
    private final long millisPerExperience;
    private final int[] rankedPoints;
    private final int[] soloLeaguePoints;
    private final int[] duoLeaguePoints;
    private final int[] levelExperience;

    public ProgressRules(
            @Value("${userdata.progress.enabled:true}") boolean enabled,
            @Value("${userdata.progress.experience:3,2,1,1}") int[] experience,
            @Value("${userdata.progress.duo-experience:3,1}") int[] duoExperience,
            @Value("${userdata.progress.ranked-points:20,10,-10,-20}") int[] rankedPoints,
            @Value("${userdata.progress.solo-league-points:20,10,-10,-20}") int[] soloLeaguePoints,
            @Value("${userdata.progress.duo-league-points:20,-20}") int[] duoLeaguePoints,
            @Value("${userdata.progress.level-experience:}") int[] levelExperience,
            @Value("${userdata.progress.millis-per-experience:60000}") long millisPerExperience) {
        if (millisPerExperience <= 0 || Arrays.stream(duoExperience).anyMatch(value -> value < 0)
                || Arrays.stream(experience).anyMatch(value -> value < 0)
                || Arrays.stream(levelExperience).anyMatch(value -> value <= 0)) {
            throw new IllegalArgumentException("Invalid experience multiplier, duration or level cost");
        }
        this.enabled = enabled;
        this.duoExperience = duoExperience.clone();
        this.millisPerExperience = millisPerExperience;
        this.experience = experience.clone();
        this.rankedPoints = rankedPoints.clone();
        this.soloLeaguePoints = soloLeaguePoints.clone();
        this.duoLeaguePoints = duoLeaguePoints.clone();
        this.levelExperience = levelExperience.clone();
    }

    public boolean enabled() {
        return enabled;
    }

    // Missing entries defer settlement. An explicitly configured zero is a valid award.
    public Optional<Award> award(String roomType, String gameMode, int rank, long durationMillis) {
        boolean duo = "duo".equals(gameMode);
        int[] multipliers = duo ? duoExperience : experience;
        if (!enabled || durationMillis < 0 || rank < 1 || rank > (duo ? 2 : 4)
                || rank > multipliers.length || roomType == null || (!duo && !"solo".equals(gameMode))) {
            return Optional.empty();
        }
        int index = rank - 1;
        long base = durationMillis / millisPerExperience;
        int xp = Math.toIntExact(Math.multiplyExact(base, multipliers[index]));
        if ("custom".equals(roomType) || "match".equals(roomType)) {
            return Optional.of(new Award(xp, 0, 0, 0));
        }
        boolean ranked = "ranked".equals(roomType);
        if (!ranked && !"league".equals(roomType)) {
            return Optional.empty();
        }
        int[] points = duo ? duoLeaguePoints : (ranked ? rankedPoints : soloLeaguePoints);
        if (index >= points.length) {
            return Optional.empty();
        }
        int delta = points[index];
        return Optional.of(new Award(xp, ranked ? delta : 0,
                !ranked && !duo ? delta : 0, !ranked && duo ? delta : 0));
    }

    public OptionalInt nextLevel(int level) {
        return enabled && level >= 1 && level <= levelExperience.length
                ? OptionalInt.of(levelExperience[level - 1]) : OptionalInt.empty();
    }
}
