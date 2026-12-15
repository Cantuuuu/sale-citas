-- +goose Up
CREATE TABLE services (
    id uuid PRIMARY KEY,
    install_id uuid NOT NULL,
    name text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 40),
    minutes integer NOT NULL CHECK (minutes IN (15, 30, 45, 60, 90, 120, 180)),
    price_cents bigint NOT NULL CHECK (price_cents BETWEEN 100 AND 2000000),
    active boolean NOT NULL DEFAULT true,
    UNIQUE (install_id, id)
);

CREATE TABLE rules (
    install_id uuid PRIMARY KEY,
    deposit_kind text NOT NULL CHECK (deposit_kind IN ('fixed', 'percent', 'full')),
    deposit_value bigint NOT NULL,
    refund_hours integer NOT NULL CHECK (refund_hours IN (0, 3, 24)),
    open_days integer[] NOT NULL CHECK (
        cardinality(open_days) <= 7 AND open_days <@ ARRAY[1, 2, 3, 4, 5, 6, 7]::integer[]
    ),
    opens_at time NOT NULL CHECK (
        extract(second FROM opens_at) = 0 AND extract(minute FROM opens_at)::integer % 30 = 0
    ),
    closes_at time NOT NULL CHECK (
        extract(second FROM closes_at) = 0 AND extract(minute FROM closes_at)::integer % 30 = 0
    ),
    capacity integer NOT NULL CHECK (capacity BETWEEN 1 AND 5),
    days_ahead integer NOT NULL CHECK (days_ahead BETWEEN 0 AND 14),
    CHECK (
        (deposit_kind = 'fixed' AND deposit_value BETWEEN 100 AND 500000) OR
        (deposit_kind = 'percent' AND deposit_value BETWEEN 10 AND 100) OR
        (deposit_kind = 'full' AND deposit_value = 0)
    ),
    CHECK (opens_at < closes_at)
);

CREATE TABLE appointments (
    id uuid PRIMARY KEY,
    install_id uuid NOT NULL,
    folio text NOT NULL CHECK (folio ~ '^C-[23456789ABCDEFGHJKMNPQRSTUVWXYZ]{6}$'),
    service_id uuid NOT NULL,
    service_name text NOT NULL,
    minutes integer NOT NULL CHECK (minutes IN (15, 30, 45, 60, 90, 120, 180)),
    price_cents bigint NOT NULL CHECK (price_cents BETWEEN 100 AND 2000000),
    deposit_cents bigint NOT NULL CHECK (deposit_cents BETWEEN 1 AND price_cents),
    refund_hours integer NOT NULL CHECK (refund_hours IN (0, 3, 24)),
    starts_at timestamptz NOT NULL,
    status text NOT NULL CHECK (status IN ('held', 'booked', 'arrived', 'paid', 'cancelled', 'refund_pending', 'refunded', 'no_show')),
    hold_until timestamptz,
    conflict boolean NOT NULL DEFAULT false,
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (install_id, folio),
    UNIQUE (install_id, id),
    FOREIGN KEY (install_id, service_id) REFERENCES services (install_id, id),
    CHECK (status <> 'held' OR hold_until IS NOT NULL)
);
CREATE INDEX appointments_install_starts ON appointments (install_id, starts_at);

CREATE TABLE charges (
    id uuid PRIMARY KEY,
    install_id uuid NOT NULL,
    appointment_id uuid NOT NULL,
    kind text NOT NULL CHECK (kind IN ('deposit', 'rest')),
    source text NOT NULL CHECK (source IN ('customer', 'team', 'cash')),
    amount_cents bigint NOT NULL CHECK (amount_cents > 0),
    created_at timestamptz NOT NULL DEFAULT now(),
    payment_id uuid UNIQUE,
    paid_at timestamptz,
    FOREIGN KEY (install_id, appointment_id) REFERENCES appointments (install_id, id)
);

-- +goose Down
DROP TABLE charges;
DROP TABLE appointments;
DROP TABLE rules;
DROP TABLE services;
