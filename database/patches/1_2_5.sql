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

-- PostgreSQL's ISO output signs each negative component. xs:duration signs the whole value.
SET LOCAL IntervalStyle = 'iso_8601';

CREATE FUNCTION basyx_1_2_5_duration(iso_text text, element_id bigint, column_name text)
RETURNS text LANGUAGE plpgsql STRICT AS $duration$
BEGIN
  IF iso_text LIKE 'P%' THEN
    IF strpos(iso_text, '-') = 0 THEN
      RETURN iso_text;
    END IF;
    -- In ISO output a positive component starts with a digit immediately after a designator.
    IF iso_text !~ '[PTYMDH][0-9]' THEN
      RETURN '-' || replace(iso_text, '-', '');
    END IF;
  END IF;
  RAISE EXCEPTION 'BASYXCFG-DURATION-CONFLICT: basic_event_element.id % % cannot represent % as xs:duration',
    element_id, column_name, iso_text;
END;
$duration$;

-- No repository query filters or sorts by last_update. A B-tree key on the whole string limits fractional precision.
DROP INDEX IF EXISTS ix_bee_lastupd;

-- Legacy timestamps are rendered in UTC with a "+00:00" offset, independent of TimeZone and
-- DateStyle, like the Property and Range values in patch 1.2.4.
ALTER TABLE basic_event_element
  ALTER COLUMN last_update TYPE TEXT
    USING regexp_replace(to_json(timezone('UTC', last_update)) #>> '{}', '^(.+) BC$', E'-\\1') || CASE WHEN isfinite(last_update) THEN '+00:00' ELSE '' END,
  ALTER COLUMN min_interval TYPE TEXT USING basyx_1_2_5_duration(min_interval::text, id, 'min_interval'),
  ALTER COLUMN max_interval TYPE TEXT USING basyx_1_2_5_duration(max_interval::text, id, 'max_interval');

DROP FUNCTION basyx_1_2_5_duration(text, bigint, text);

UPDATE basyxsystem
SET schema_version = 'v1.2.5',
    state = 'clean'
WHERE identifier = (
  SELECT identifier
  FROM basyxsystem
  ORDER BY identifier ASC
  LIMIT 1
);
