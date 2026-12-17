-- 0118 rollback reference.
-- This migration is an authorization repair/normalization step; do not remove
-- the built-in admin role's broad grants automatically during production rollback.

DELETE FROM schema_migrations WHERE version = '0118';
