-- A split belongs to a visit. Only a replacement of the whole allocation
-- can retire old shares and add new ones. PostgreSQL assigns their IDs.
GRANT SELECT,
    INSERT (id, vehicle_id, incurred_on, description, event_id, category, expected,
            vendor, cost, currency, payment_source, payment_wallet, card_present, notes),
    UPDATE (vehicle_id, incurred_on, description, event_id, category, expected,
            vendor, cost, currency, payment_source, payment_wallet, card_present, notes, deleted)
    ON public.expenses TO SESSION_USER;
GRANT SELECT, INSERT (work_record_id, amount, work_kind, expected), UPDATE (deleted)
    ON public.work_record_splits TO SESSION_USER;
GRANT SELECT ON public.work_costs TO SESSION_USER;
GRANT SELECT (expense_id), INSERT (expense_id) ON public.media_attachments TO SESSION_USER;
