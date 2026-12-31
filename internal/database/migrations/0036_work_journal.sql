-- Journal posts follow their job through reassignment and withdrawal.
-- They have no independent vehicle history or service credit.
CREATE TABLE public.work_updates (
    id uuid PRIMARY KEY DEFAULT uuidv7(),
    work_record_id uuid NOT NULL REFERENCES public.work_records(id),
    notes text NOT NULL DEFAULT '',
    added timestamp with time zone NOT NULL DEFAULT CURRENT_TIMESTAMP,
    changed timestamp with time zone NOT NULL DEFAULT CURRENT_TIMESTAMP,
    deleted timestamp with time zone,
    added_by uuid REFERENCES public.users(id),
    changed_by uuid REFERENCES public.users(id),
    UNIQUE (id, work_record_id)
);
CREATE TRIGGER work_updates_stamp_record BEFORE INSERT OR UPDATE ON public.work_updates
    FOR EACH ROW EXECUTE FUNCTION public.stamp_record();
CREATE INDEX work_updates_journal_idx ON public.work_updates (work_record_id, added DESC, id DESC)
    WHERE deleted IS NULL;
COMMENT ON TABLE public.work_updates IS 'One contribution to a job. The filing account is the author, independent of technician credit.';

-- Keep the job as the sole attachment destination. The optional grouping
-- cannot refer to another job or be applied to a non-work attachment.
ALTER TABLE public.media_attachments
    ADD COLUMN work_update_id uuid,
    ADD CHECK (work_update_id IS NULL OR work_record_id IS NOT NULL),
    ADD FOREIGN KEY (work_update_id, work_record_id) REFERENCES public.work_updates(id, work_record_id);
CREATE INDEX media_attachments_update_idx ON public.media_attachments (work_update_id, id)
    WHERE work_update_id IS NOT NULL AND deleted IS NULL;
COMMENT ON COLUMN public.media_attachments.work_update_id IS 'Journal post that supplied this job attachment. Other evidence on the same job can be independent.';

GRANT SELECT, INSERT (id, work_record_id, notes), UPDATE (notes, deleted)
    ON public.work_updates TO SESSION_USER;
GRANT SELECT (work_update_id), INSERT (work_update_id) ON public.media_attachments TO SESSION_USER;
