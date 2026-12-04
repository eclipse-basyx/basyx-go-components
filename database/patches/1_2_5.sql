-- ============================================================================
-- Project        : Eclipse BaSyx
-- Organization   : Fraunhofer IESE
-- File Type      : SQL Patch Script
-- Patch Version  : 1.2.5
-- Metamodel Ver. : 3.2
-- ----------------------------------------------------------------------------
-- Description:
--   Stores the lastUpdate, minInterval, and maxInterval attributes of
--   BasicEventElements as submitted text instead of TIMESTAMPTZ and INTERVAL.
--
-- Copyright (c) Eclipse BaSyx Authors and Fraunhofer IESE
-- SPDX-License-Identifier: MIT
-- ============================================================================

-- The configuration service runs this entire patch in one transaction.
SET LOCAL lock_timeout = '5s';
-- A role or database default must not abort the conversion partway.
SET LOCAL statement_timeout = 0;
-- PostgreSQL 17 and later can also end the transaction through a role or database default.
DO $timeouts$
BEGIN
  IF current_setting('server_version_num')::integer >= 170000 THEN
    PERFORM set_config('transaction_timeout', '0', true);
  END IF;
END;
$timeouts$;

-- Legacy intervals are rendered as xs:duration, for example "PT1H30M".
SET LOCAL IntervalStyle = 'iso_8601';

-- Legacy timestamps are rendered in UTC with a "+00:00" offset, independent of TimeZone and
-- DateStyle, like the Property and Range values in patch 1.2.4.
ALTER TABLE basic_event_element
  ALTER COLUMN last_update TYPE TEXT
    USING regexp_replace(to_json(timezone('UTC', last_update)) #>> '{}', '^(.+) BC$', E'-\\1') || CASE WHEN isfinite(last_update) THEN '+00:00' ELSE '' END,
  ALTER COLUMN min_interval TYPE TEXT USING min_interval::text,
  ALTER COLUMN max_interval TYPE TEXT USING max_interval::text;

UPDATE basyxsystem
SET schema_version = 'v1.2.5',
    state = 'clean'
WHERE identifier = (
  SELECT identifier
  FROM basyxsystem
  ORDER BY identifier ASC
  LIMIT 1
);
