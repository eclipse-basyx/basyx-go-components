-- ============================================================================
-- Project        : Eclipse BaSyx
-- Organization   : Fraunhofer IESE
-- File Type      : SQL Patch Script
-- Patch Version  : 1.2.7
-- Metamodel Ver. : 3.2
-- ----------------------------------------------------------------------------
-- Description:
--   Closes the position gaps that earlier deletions left in the Submodel
--   references of shells and the Submodel Descriptors of AAS Descriptors.
--
-- Copyright (c) Eclipse BaSyx Authors and Fraunhofer IESE
-- SPDX-License-Identifier: MIT
-- ============================================================================

-- The configuration service runs this entire patch in one transaction.
SET LOCAL lock_timeout = '5s';
-- A role or database default must not abort the update partway.
SET LOCAL statement_timeout = 0;
-- PostgreSQL 17 and later can also end the transaction through a role or database default.
DO $timeouts$
BEGIN
  IF current_setting('server_version_num')::integer >= 170000 THEN
    PERFORM set_config('transaction_timeout', '0', true);
  END IF;
END;
$timeouts$;

UPDATE aas_submodel_reference AS item
SET position = ordered.list_index
FROM (
  SELECT id, ROW_NUMBER() OVER (PARTITION BY aas_id ORDER BY position, id) - 1 AS list_index
  FROM aas_submodel_reference
) AS ordered
WHERE item.id = ordered.id
  AND item.position <> ordered.list_index;

UPDATE submodel_descriptor AS item
SET position = ordered.list_index
FROM (
  SELECT descriptor_id,
         ROW_NUMBER() OVER (PARTITION BY aas_descriptor_id ORDER BY position, descriptor_id) - 1 AS list_index
  FROM submodel_descriptor
  WHERE aas_descriptor_id IS NOT NULL
) AS ordered
WHERE item.descriptor_id = ordered.descriptor_id
  AND item.position <> ordered.list_index;

UPDATE basyxsystem
SET schema_version = 'v1.2.7',
    state = 'clean'
WHERE identifier = (
  SELECT identifier
  FROM basyxsystem
  ORDER BY identifier ASC
  LIMIT 1
);
