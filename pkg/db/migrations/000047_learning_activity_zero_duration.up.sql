ALTER TABLE lesson_activities
    DROP CONSTRAINT lesson_activities_estimated_minutes_check,
    ADD CONSTRAINT lesson_activities_estimated_minutes_check CHECK (estimated_minutes BETWEEN 0 AND 180);
