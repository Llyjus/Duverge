package com.duverge.userdata.unit_test.error;

import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertTrue;

import org.hibernate.exception.ConstraintViolationException;
import org.junit.jupiter.api.Test;
import org.springframework.dao.DataIntegrityViolationException;

import com.duverge.userdata.error.DatabaseConstraintClassifier;

class DatabaseConstraintClassifierTests {

    @Test
    void findsExpectedConstraintThroughWrappedCauses() {
        var violation = new ConstraintViolationException(
                "duplicate key", null, "PUBLIC.UK_USERS_ACCOUNT_ID");
        var wrapped = new DataIntegrityViolationException("database write failed", violation);

        assertTrue(DatabaseConstraintClassifier.violates(wrapped, "uk_users_account_id"));
    }

    @Test
    void matchesConstraintCaseInsensitivelyAndAtNameBoundaries() {
        assertTrue(violates("UK_MESSAGES_ID"));
        assertTrue(violates("schema.uk_messages_id"));
        assertTrue(violates("uk_messages_id-index"));
    }

    @Test
    void doesNotMatchPartialNamesOrDifferentConstraints() {
        assertFalse(violates("uk_messages_identity"));
        assertFalse(violates("uk_users_account_id"));
        assertFalse(DatabaseConstraintClassifier.violates(null, "uk_messages_id"));
    }

    @Test
    void doesNotMatchViolationsWithoutAConstraintName() {
        var violation = new ConstraintViolationException("constraint failed", null, null);

        assertFalse(DatabaseConstraintClassifier.violates(violation, "uk_messages_id"));
    }

    private static boolean violates(String constraintName) {
        var violation = new ConstraintViolationException("constraint failed", null, constraintName);
        return DatabaseConstraintClassifier.violates(violation, "uk_messages_id");
    }
}
