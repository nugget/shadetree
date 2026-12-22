-- The role exists only for this transaction and needs no login.
DO $test$
DECLARE
    writer text := 'test_writer_' || replace(uuidv7()::text, '-', '');
    actor uuid;
    former uuid;
    car uuid;
BEGIN
    INSERT INTO users(username) VALUES ('technician') RETURNING id INTO actor;
    INSERT INTO users(username, disabled) VALUES ('former', now()) RETURNING id INTO former;
    EXECUTE format('CREATE ROLE %I NOLOGIN', writer);
    EXECUTE format('GRANT %I TO %I', writer, current_user);
    EXECUTE format('GRANT USAGE ON SCHEMA public TO %I', writer);
    EXECUTE format('GRANT SELECT ON users TO %I', writer);
    EXECUTE format('GRANT SELECT, INSERT, UPDATE ON vehicles TO %I', writer);
    EXECUTE format('SET LOCAL ROLE %I', writer);

    BEGIN
        INSERT INTO vehicles(display_name) VALUES ('Missing actor');
        RAISE EXCEPTION 'An unattributed application write succeeded';
    EXCEPTION WHEN insufficient_privilege THEN NULL;
    END;
    PERFORM set_config('shadetree.user_id', former::text, true);
    BEGIN
        INSERT INTO vehicles(display_name) VALUES ('Disabled actor');
        RAISE EXCEPTION 'A disabled account wrote a record';
    EXCEPTION WHEN insufficient_privilege THEN NULL;
    END;

    PERFORM set_config('shadetree.user_id', actor::text, true);
    INSERT INTO vehicles(display_name, added_by, changed_by)
        VALUES ('Example', former, former) RETURNING id INTO car;
    UPDATE vehicles SET added_by = former, changed_by = former, deleted = now() WHERE id = car;
    ASSERT (SELECT added_by = actor AND changed_by = actor AND deleted IS NOT NULL
            FROM vehicles WHERE id = car);
END
$test$;
