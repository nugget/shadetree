-- Corrections preserve the term's identity and its original evidence.
GRANT SELECT,
    INSERT (id, vehicle_id, jurisdiction, registration_class, plate, issued_on,
            starts_on, expires_on, remind_on, cost, currency, payment_source,
            payment_wallet, card_present, notes),
    UPDATE (vehicle_id, jurisdiction, registration_class, plate, issued_on,
            starts_on, expires_on, remind_on, cost, currency, payment_source,
            payment_wallet, card_present, notes, deleted)
    ON public.registrations TO SESSION_USER;

GRANT SELECT ON public.registration_renewals TO SESSION_USER;

GRANT SELECT (registration_id), INSERT (registration_id)
    ON public.media_attachments TO SESSION_USER;
