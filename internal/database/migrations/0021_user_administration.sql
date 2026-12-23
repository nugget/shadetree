-- Account maintenance uses the application login and the authenticated
-- administrator as actor. Keep handles, token creation and audit stamps
-- outside the writable profile.
GRANT SELECT (username, display_name),
      INSERT (id, username, display_name, role),
      UPDATE (username, display_name, role, disabled)
ON public.users TO SESSION_USER;

-- Disabling an account revokes outstanding bearer credentials. Issuing
-- credentials still requires a separate CLI operation.
GRANT UPDATE (revoked) ON public.api_tokens TO SESSION_USER;

ALTER TABLE public.provisioning_tokens ADD COLUMN issued_by uuid REFERENCES public.users(id);
COMMENT ON TABLE public.provisioning_tokens IS 'One-time permission to enroll a passkey. Consume only in the successful registration transaction.';
COMMENT ON COLUMN public.provisioning_tokens.issued_by IS 'Administrator who issued this link through the API. Null for CLI issuance.';
GRANT INSERT (user_id, token_hash, origin, recovery, issued_by),
      UPDATE (revoked) ON public.provisioning_tokens TO SESSION_USER;
