-- Spec 029 T006 (plan decision 10): why a change was made, when it was
-- made for something else. An applied recommendation's change carries
-- "investigation:<iid>/recommendation:<rid>". Null for everything else.
ALTER TABLE audit_log ADD COLUMN cause TEXT;
