CREATE TABLE IF NOT EXISTS users (
	id BIGSERIAL PRIMARY KEY,
	username VARCHAR(50) NOT NULL,
	email VARCHAR(255) NOT NULL UNIQUE,
	password_hash TEXT NOT NULL,
	role VARCHAR(20) NOT NULL CHECK (role IN ('customer', 'restaurant', 'rider', 'admin')),
	city VARCHAR(100) NOT NULL DEFAULT '',
	lat DOUBLE PRECISION,
	lng DOUBLE PRECISION,
	created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

ALTER TABLE users ADD COLUMN IF NOT EXISTS city VARCHAR(100) NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN IF NOT EXISTS lat DOUBLE PRECISION;
ALTER TABLE users ADD COLUMN IF NOT EXISTS lng DOUBLE PRECISION;

DO $$
BEGIN
	IF EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'users_role_check') THEN
		ALTER TABLE users DROP CONSTRAINT users_role_check;
	END IF;
	ALTER TABLE users ADD CONSTRAINT users_role_check CHECK (role IN ('admin', 'customer', 'restaurant', 'rider'));
END $$;

CREATE TABLE IF NOT EXISTS restaurant_profiles (
	id BIGSERIAL PRIMARY KEY,
	owner_user_id BIGINT NOT NULL UNIQUE REFERENCES users(id),
	name VARCHAR(150) NOT NULL,
	description TEXT NOT NULL DEFAULT '',
	address TEXT NOT NULL,
	city VARCHAR(100) NOT NULL DEFAULT '',
	lat DOUBLE PRECISION NOT NULL DEFAULT 0,
	lng DOUBLE PRECISION NOT NULL DEFAULT 0,
	is_open BOOLEAN NOT NULL DEFAULT FALSE,
	created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
	updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

ALTER TABLE restaurant_profiles ADD COLUMN IF NOT EXISTS city VARCHAR(100) NOT NULL DEFAULT '';
ALTER TABLE restaurant_profiles ADD COLUMN IF NOT EXISTS lat DOUBLE PRECISION NOT NULL DEFAULT 0;
ALTER TABLE restaurant_profiles ADD COLUMN IF NOT EXISTS lng DOUBLE PRECISION NOT NULL DEFAULT 0;

CREATE INDEX IF NOT EXISTS idx_restaurants_city_open ON restaurant_profiles (LOWER(city), is_open);

CREATE TABLE IF NOT EXISTS rider_profiles (
	user_id BIGINT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
	capacity INTEGER NOT NULL DEFAULT 2 CHECK (capacity >= 1 AND capacity <= 10),
	active_orders INTEGER NOT NULL DEFAULT 0 CHECK (active_orders >= 0),
	is_online BOOLEAN NOT NULL DEFAULT FALSE,
	is_available BOOLEAN NOT NULL DEFAULT TRUE,
	city VARCHAR(100) NOT NULL DEFAULT '',
	last_lat DOUBLE PRECISION,
	last_lng DOUBLE PRECISION,
	heading DOUBLE PRECISION NOT NULL DEFAULT 0,
	speed_kmh DOUBLE PRECISION NOT NULL DEFAULT 25,
	last_seen_at TIMESTAMPTZ,
	updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
	CHECK (active_orders <= capacity)
);

CREATE INDEX IF NOT EXISTS idx_rider_profiles_online ON rider_profiles (is_online, is_available, last_seen_at);

CREATE TABLE IF NOT EXISTS products (
	id BIGSERIAL PRIMARY KEY,
	restaurant_id BIGINT NOT NULL REFERENCES restaurant_profiles(id) ON DELETE CASCADE,
	name VARCHAR(150) NOT NULL,
	description TEXT NOT NULL DEFAULT '',
	category VARCHAR(100) NOT NULL DEFAULT '',
	price NUMERIC(10,2) NOT NULL CHECK (price >= 0),
	image_url TEXT NOT NULL DEFAULT '',
	is_available BOOLEAN NOT NULL DEFAULT TRUE,
	created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
	updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_products_restaurant ON products(restaurant_id);
CREATE INDEX IF NOT EXISTS idx_products_available ON products(restaurant_id, is_available);

CREATE TABLE IF NOT EXISTS carts (
	id BIGSERIAL PRIMARY KEY,
	customer_id BIGINT NOT NULL UNIQUE REFERENCES users(id) ON DELETE CASCADE,
	restaurant_id BIGINT REFERENCES restaurant_profiles(id),
	updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS cart_items (
	id BIGSERIAL PRIMARY KEY,
	cart_id BIGINT NOT NULL REFERENCES carts(id) ON DELETE CASCADE,
	product_id BIGINT NOT NULL REFERENCES products(id),
	quantity INTEGER NOT NULL CHECK (quantity > 0),
	UNIQUE(cart_id, product_id)
);

CREATE TABLE IF NOT EXISTS orders (
	id BIGSERIAL PRIMARY KEY,
	customer_id BIGINT NOT NULL REFERENCES users(id),
	restaurant_id BIGINT NOT NULL REFERENCES restaurant_profiles(id),
	assigned_rider_id BIGINT REFERENCES users(id),
	status VARCHAR(20) NOT NULL DEFAULT 'PLACED' CHECK (status IN ('PLACED', 'ACCEPTED', 'READY', 'PICKED_UP', 'DELIVERED', 'CANCELLED')),
	payment_status VARCHAR(20) NOT NULL DEFAULT 'PENDING' CHECK (payment_status IN ('PENDING', 'PAID', 'FAILED', 'REFUNDED')),
	razorpay_order_id VARCHAR(100),
	razorpay_payment_id VARCHAR(100),
	idempotency_key VARCHAR(100) NOT NULL,
	request_hash CHAR(64) NOT NULL,
	total_amount NUMERIC(12,2) NOT NULL CHECK (total_amount >= 0),
	surge_multiplier NUMERIC(5,2) NOT NULL DEFAULT 1.00,
	delivery_address TEXT NOT NULL DEFAULT '',
	delivery_city VARCHAR(100) NOT NULL DEFAULT '',
	delivery_lat DOUBLE PRECISION,
	delivery_lng DOUBLE PRECISION,
	cancellation_reason TEXT NOT NULL DEFAULT '',
	delay_reason VARCHAR(64) NOT NULL DEFAULT 'none',
	accepted_at TIMESTAMPTZ,
	ready_at TIMESTAMPTZ,
	dispatched_at TIMESTAMPTZ,
	picked_up_at TIMESTAMPTZ,
	delivered_at TIMESTAMPTZ,
	cancelled_at TIMESTAMPTZ,
	created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
	updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
	UNIQUE(customer_id, idempotency_key)
);

ALTER TABLE orders ADD COLUMN IF NOT EXISTS payment_status VARCHAR(20) NOT NULL DEFAULT 'PENDING';
ALTER TABLE orders ADD COLUMN IF NOT EXISTS razorpay_order_id VARCHAR(100);
ALTER TABLE orders ADD COLUMN IF NOT EXISTS razorpay_payment_id VARCHAR(100);
ALTER TABLE orders ADD COLUMN IF NOT EXISTS surge_multiplier NUMERIC(5,2) NOT NULL DEFAULT 1.00;
ALTER TABLE orders ADD COLUMN IF NOT EXISTS delivery_address TEXT NOT NULL DEFAULT '';
ALTER TABLE orders ADD COLUMN IF NOT EXISTS delivery_city VARCHAR(100) NOT NULL DEFAULT '';
ALTER TABLE orders ADD COLUMN IF NOT EXISTS delivery_lat DOUBLE PRECISION;
ALTER TABLE orders ADD COLUMN IF NOT EXISTS delivery_lng DOUBLE PRECISION;
ALTER TABLE orders ADD COLUMN IF NOT EXISTS delay_reason VARCHAR(64) NOT NULL DEFAULT 'none';
ALTER TABLE orders ADD COLUMN IF NOT EXISTS accepted_at TIMESTAMPTZ;
ALTER TABLE orders ADD COLUMN IF NOT EXISTS ready_at TIMESTAMPTZ;
ALTER TABLE orders ADD COLUMN IF NOT EXISTS dispatched_at TIMESTAMPTZ;
ALTER TABLE orders ADD COLUMN IF NOT EXISTS picked_up_at TIMESTAMPTZ;
ALTER TABLE orders ADD COLUMN IF NOT EXISTS delivered_at TIMESTAMPTZ;
ALTER TABLE orders ADD COLUMN IF NOT EXISTS cancelled_at TIMESTAMPTZ;

CREATE INDEX IF NOT EXISTS idx_orders_restaurant_status ON orders(restaurant_id, status);
CREATE INDEX IF NOT EXISTS idx_orders_rider_status ON orders(assigned_rider_id, status);
CREATE INDEX IF NOT EXISTS idx_orders_customer ON orders(customer_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_orders_delay ON orders(delay_reason) WHERE delay_reason <> 'none';

CREATE TABLE IF NOT EXISTS order_items (
	id BIGSERIAL PRIMARY KEY,
	order_id BIGINT NOT NULL REFERENCES orders(id) ON DELETE CASCADE,
	product_id BIGINT NOT NULL REFERENCES products(id),
	product_name VARCHAR(150) NOT NULL,
	unit_price NUMERIC(10,2) NOT NULL,
	quantity INTEGER NOT NULL CHECK (quantity > 0),
	line_total NUMERIC(12,2) NOT NULL
);

CREATE TABLE IF NOT EXISTS order_status_history (
	id BIGSERIAL PRIMARY KEY,
	order_id BIGINT NOT NULL REFERENCES orders(id) ON DELETE CASCADE,
	old_status VARCHAR(20),
	new_status VARCHAR(20) NOT NULL,
	changed_by BIGINT NOT NULL REFERENCES users(id),
	note TEXT NOT NULL DEFAULT '',
	created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_order_history_order ON order_status_history(order_id, created_at);

CREATE TABLE IF NOT EXISTS dispatch_jobs (
	order_id BIGINT PRIMARY KEY REFERENCES orders(id) ON DELETE CASCADE,
	status VARCHAR(20) NOT NULL DEFAULT 'QUEUED' CHECK (status IN ('QUEUED', 'OFFERED', 'ASSIGNED', 'EXHAUSTED', 'CANCELLED')),
	attempts INTEGER NOT NULL DEFAULT 0,
	current_radius_km DOUBLE PRECISION NOT NULL DEFAULT 5.0,
	surge_multiplier NUMERIC(5,2) NOT NULL DEFAULT 1.00,
	last_error TEXT NOT NULL DEFAULT '',
	next_attempt_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
	created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
	updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_dispatch_jobs_queued ON dispatch_jobs(status, next_attempt_at);

CREATE TABLE IF NOT EXISTS dispatch_offers (
	id BIGSERIAL PRIMARY KEY,
	order_id BIGINT NOT NULL REFERENCES orders(id) ON DELETE CASCADE,
	rider_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	status VARCHAR(20) NOT NULL DEFAULT 'PENDING' CHECK (status IN ('PENDING', 'ACCEPTED', 'DECLINED', 'EXPIRED', 'SUPERSEDED')),
	distance_to_restaurant_km DOUBLE PRECISION NOT NULL DEFAULT 0,
	distance_to_customer_km DOUBLE PRECISION NOT NULL DEFAULT 0,
	score DOUBLE PRECISION NOT NULL DEFAULT 0,
	is_batched BOOLEAN NOT NULL DEFAULT FALSE,
	expires_at TIMESTAMPTZ NOT NULL,
	responded_at TIMESTAMPTZ,
	created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_one_pending_offer_per_order ON dispatch_offers(order_id) WHERE status = 'PENDING';
CREATE UNIQUE INDEX IF NOT EXISTS idx_one_accepted_offer_per_order ON dispatch_offers(order_id) WHERE status = 'ACCEPTED';
CREATE INDEX IF NOT EXISTS idx_dispatch_offers_rider_pending ON dispatch_offers(rider_id, status, expires_at);
CREATE INDEX IF NOT EXISTS idx_dispatch_offers_expires ON dispatch_offers(status, expires_at) WHERE status = 'PENDING';

CREATE TABLE IF NOT EXISTS payment_events (
	id BIGSERIAL PRIMARY KEY,
	provider VARCHAR(30) NOT NULL,
	event_id VARCHAR(150) NOT NULL,
	event_type VARCHAR(80) NOT NULL,
	order_id BIGINT REFERENCES orders(id) ON DELETE SET NULL,
	amount NUMERIC(12,2),
	signature TEXT NOT NULL DEFAULT '',
	payload JSONB NOT NULL,
	processed_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
	UNIQUE(provider, event_id)
);

CREATE INDEX IF NOT EXISTS idx_payment_events_order ON payment_events(order_id);
