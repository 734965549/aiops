ALTER TABLE inspection_recommendation
    DROP COLUMN IF EXISTS expected_effect,
    DROP COLUMN IF EXISTS rollback,
    DROP COLUMN IF EXISTS verification,
    DROP COLUMN IF EXISTS impact,
    DROP COLUMN IF EXISTS steps;

ALTER TABLE inspection_finding
    DROP COLUMN IF EXISTS evidence_details;
