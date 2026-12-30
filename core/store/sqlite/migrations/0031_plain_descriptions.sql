-- Descriptions Serendip wrote itself named its own design documents, which
-- mean nothing to whoever reads them (spec 040 T019).
UPDATE resources SET spec = replace(spec, '"bootstrap administrator (spec 017)"', '"the first administrator, from the setup"')
WHERE kind = 'RoleAssignment' AND spec LIKE '%"bootstrap administrator (spec 017)"%';
UPDATE resources SET spec = replace(spec, '"migrated from unscoped API key (spec 017)"', '"an API key from before keys had roles"')
WHERE kind = 'RoleAssignment' AND spec LIKE '%"migrated from unscoped API key (spec 017)"%';
UPDATE resources SET spec = replace(spec, '"the node''s own agent (spec 031); written with its credential"', '"the node''s own agent; written with its credential"')
WHERE kind = 'RoleAssignment' AND spec LIKE '%"the node''s own agent (spec 031); written with its credential"%';
