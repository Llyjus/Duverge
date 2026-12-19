package com.duverge.userdata.service;

import com.duverge.userdata.service.ProgressRules.Award;

/**
 * Implement as an ordered Spring bean to adjust a base award (for example a win streak).
 * Called inside settlement with the player locked. Implementations must not send
 * external side effects because a rolled-back transaction may be retried.
 */
@FunctionalInterface
public interface ProgressAdjustment {
    record Context(String completionId, String accountId, String roomType, String gameMode,
            int rank, long durationMillis, long completedAtUnixMillis) { }

    Award adjust(Context context, Award current);
}
