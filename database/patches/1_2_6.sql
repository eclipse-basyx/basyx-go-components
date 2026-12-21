-- ============================================================================
-- Project        : Eclipse BaSyx
-- Organization   : Fraunhofer IESE
-- File Type      : SQL Patch Script
-- Patch Version  : 1.2.6
-- Metamodel Ver. : 3.2
-- ----------------------------------------------------------------------------
-- Description:
--   Identifies the worker claim that may finish a pending delivery.
--   next_attempt_at also sets the expiry time of a claim.
--
-- Copyright (c) Eclipse BaSyx Authors and Fraunhofer IESE
-- SPDX-License-Identifier: MIT
-- ============================================================================

SET LOCAL lock_timeout = '5s';

ALTER TABLE event_outbox ADD COLUMN claim_id UUID;

UPDATE basyxsystem
SET schema_version = 'v1.2.6',
    state = 'clean'
WHERE identifier = (
  SELECT identifier
  FROM basyxsystem
  ORDER BY identifier ASC
  LIMIT 1
);
