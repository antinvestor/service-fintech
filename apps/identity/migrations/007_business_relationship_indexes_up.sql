-- A profile can hold one live relationship of each type in a business/branch
-- partition (for example a customer AND a supplier relationship), and the same
-- profile can be a customer in several partitions. Contactless relationships
-- (profile_id = '') may repeat by name; DELETED rows do not block a new one.
CREATE UNIQUE INDEX IF NOT EXISTS uq_business_relationships_profile
    ON business_relationships (tenant_id, partition_id, relationship_type, profile_id)
    WHERE profile_id <> ''
      AND state <> 4
      AND deleted_at IS NULL;

CREATE INDEX IF NOT EXISTS idx_business_relationships_scope_type
    ON business_relationships (tenant_id, partition_id, relationship_type)
    WHERE deleted_at IS NULL;
