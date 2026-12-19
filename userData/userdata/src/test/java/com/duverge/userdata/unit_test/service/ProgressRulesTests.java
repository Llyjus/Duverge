package com.duverge.userdata.unit_test.service;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertThrows;
import static org.junit.jupiter.api.Assertions.assertTrue;

import org.junit.jupiter.api.Test;
import org.springframework.context.annotation.AnnotationConfigApplicationContext;

import com.duverge.userdata.service.ProgressRules;
import com.duverge.userdata.service.ProgressRules.Award;

class ProgressRulesTests {
    @Test
    void defaultsUseWholeMinutesAndIndependentCompetitionScores() {
        try (var context = new AnnotationConfigApplicationContext(ProgressRules.class)) {
            var rules = context.getBean(ProgressRules.class);
            assertTrue(rules.enabled());
            assertTrue(rules.nextLevel(1).isEmpty());
            assertEquals(new Award(0, 0, 0, 0), rules.award("custom", "solo", 1, 59999).orElseThrow());
            assertEquals(new Award(6, 0, 0, 0), rules.award("match", "duo", 1, 120000).orElseThrow());
            assertEquals(new Award(3, 20, 0, 0), rules.award("ranked", "solo", 1, 60000).orElseThrow());
            assertEquals(new Award(2, 0, 10, 0), rules.award("league", "solo", 2, 119999).orElseThrow());
            assertEquals(new Award(1, -10, 0, 0), rules.award("ranked", "solo", 3, 60000).orElseThrow());
            assertEquals(new Award(1, 0, -20, 0), rules.award("league", "solo", 4, 60000).orElseThrow());
            assertEquals(new Award(1, -20, 0, 0), rules.award("ranked", "duo", 2, 60000).orElseThrow());
            assertEquals(new Award(3, 0, 0, 20), rules.award("league", "duo", 1, 60000).orElseThrow());
            assertThrows(ArithmeticException.class, () -> rules.award("match", "solo", 1, Long.MAX_VALUE));
        }
    }

    @Test
    void disabledAndMissingEntriesDeferScoringButZeroIsValid() {
        int[] empty = {};
        int[] values = {1};
        var disabled = new ProgressRules(false, values, values, values, values, values, values, 1);
        assertTrue(disabled.award("ranked", "solo", 1, 1).isEmpty());
        assertTrue(disabled.nextLevel(1).isEmpty());
        var rules = new ProgressRules(true, values, empty, new int[]{0}, empty, empty, empty, 1000);
        assertEquals(new Award(2, 0, 0, 0), rules.award("ranked", "solo", 1, 2500).orElseThrow());
        assertTrue(rules.award("league", "solo", 1, 1).isEmpty());
        assertTrue(rules.award("match", "solo", 2, 1).isEmpty());
        assertTrue(rules.award("match", "unknown", 1, 1).isEmpty());
        assertTrue(rules.award("unknown", "solo", 1, 1).isEmpty());
        assertTrue(rules.award("ranked", "solo", 0, 1).isEmpty());
        assertTrue(rules.award("match", "solo", 1, -1).isEmpty());
    }

    @Test
    void levelCostsArePositiveAndIndexedByCurrentLevel() {
        int[] empty = {};
        var rules = new ProgressRules(true, empty, empty, empty, empty, empty, new int[]{100, 200}, 60000);
        assertTrue(rules.nextLevel(0).isEmpty());
        assertEquals(100, rules.nextLevel(1).orElseThrow());
        assertEquals(200, rules.nextLevel(2).orElseThrow());
        assertTrue(rules.nextLevel(3).isEmpty());
        assertThrows(IllegalArgumentException.class,
                () -> new ProgressRules(true, empty, empty, empty, empty, empty, new int[]{0}, 60000));
    }
}
