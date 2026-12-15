-- Audience-first access path for scoped retrieval. The Phase 3 unique slot
-- index leads with category, so it cannot serve "all slots for one audience".
CREATE INDEX IF NOT EXISTS idx_report_memory_items_audience
    ON report_memory_items(company_id, section, locale)
    WHERE company_id IS NOT NULL;
