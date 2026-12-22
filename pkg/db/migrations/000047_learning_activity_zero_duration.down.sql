-- Reject rollback if a zero-duration activity exists; do not change saved durations.
ALTER TABLE lesson_activities
    DROP CONSTRAINT lesson_activities_estimated_minutes_check,
    ADD CONSTRAINT lesson_activities_estimated_minutes_check CHECK (estimated_minutes BETWEEN 1 AND 180);
