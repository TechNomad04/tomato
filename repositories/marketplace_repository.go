package repositories

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"tomato/models"
)

type MarketplaceRepository struct{ DB *pgxpool.Pool }

type Restaurant struct {
	ID          int64   `json:"id"`
	OwnerUserID int64   `json:"owner_user_id,omitempty"`
	Name        string  `json:"name"`
	Description string  `json:"description"`
	Address     string  `json:"address"`
	City        string  `json:"city"`
	Lat         float64 `json:"lat"`
	Lng         float64 `json:"lng"`
	IsOpen      bool    `json:"is_open"`
}

type Product struct {
	ID           int64  `json:"id"`
	RestaurantID int64  `json:"restaurant_id"`
	Name         string `json:"name"`
	Description  string `json:"description"`
	Category     string `json:"category"`
	Price        string `json:"price"`
	ImageURL     string `json:"image_url"`
	IsAvailable  bool   `json:"is_available"`
}

type CartItem struct {
	ID           int64  `json:"id"`
	ProductID    int64  `json:"product_id"`
	Name         string `json:"name"`
	Price        string `json:"price"`
	Quantity     int    `json:"quantity"`
	RestaurantID int64  `json:"restaurant_id"`
}

type Order struct {
	ID              int64                `json:"id"`
	CustomerID      int64                `json:"customer_id"`
	RestaurantID    int64                `json:"restaurant_id"`
	AssignedRiderID *int64               `json:"assigned_rider_id,omitempty"`
	Status          models.OrderStatus   `json:"status"`
	PaymentStatus   models.PaymentStatus `json:"payment_status"`
	Total           string               `json:"total"`
	SurgeMultiplier float64              `json:"surge_multiplier"`
	DeliveryAddress string               `json:"delivery_address"`
	DeliveryCity    string               `json:"delivery_city"`
	DeliveryLat     *float64             `json:"delivery_lat,omitempty"`
	DeliveryLng     *float64             `json:"delivery_lng,omitempty"`
	RestaurantLat   float64              `json:"restaurant_lat"`
	RestaurantLng   float64              `json:"restaurant_lng"`
	DelayReason     string               `json:"delay_reason"`
	ETASeconds      int                  `json:"eta_seconds"`
	AcceptedAt      *time.Time           `json:"accepted_at,omitempty"`
	ReadyAt         *time.Time           `json:"ready_at,omitempty"`
	DispatchedAt    *time.Time           `json:"dispatched_at,omitempty"`
	PickedUpAt      *time.Time           `json:"picked_up_at,omitempty"`
	DeliveredAt     *time.Time           `json:"delivered_at,omitempty"`
	CancelledAt     *time.Time           `json:"cancelled_at,omitempty"`
	CreatedAt       time.Time            `json:"created_at"`
	UpdatedAt       time.Time            `json:"updated_at"`
}

type OrderHistoryEntry struct {
	ID        int64     `json:"id"`
	OrderID   int64     `json:"order_id"`
	OldStatus *string   `json:"old_status,omitempty"`
	NewStatus string    `json:"new_status"`
	ChangedBy int64     `json:"changed_by"`
	Note      string    `json:"note"`
	CreatedAt time.Time `json:"created_at"`
}

type CheckoutItem struct {
	ProductID int64 `json:"product_id"`
	Quantity  int   `json:"quantity"`
}

type CheckoutInput struct {
	Items           []CheckoutItem
	DeliveryAddress string
	DeliveryCity    string
	DeliveryLat     *float64
	DeliveryLng     *float64
}

var (
	ErrNotFound            = errors.New("not found")
	ErrForbidden           = errors.New("forbidden")
	ErrConflict            = errors.New("conflict")
	ErrUnavailable         = errors.New("restaurant or product unavailable")
	ErrInvalidTransition   = errors.New("invalid order transition")
	ErrPaymentRequired     = errors.New("payment must succeed before order can be accepted")
	ErrIdempotencyMismatch = errors.New("idempotency key was already used with a different request")
)

func (r *MarketplaceRepository) CreateRestaurant(ctx context.Context, owner int64, name, desc, address, city string, lat, lng float64) (*Restaurant, error) {
	var x Restaurant
	err := r.DB.QueryRow(ctx, `
		INSERT INTO restaurant_profiles (owner_user_id, name, description, address, city, lat, lng)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING id, owner_user_id, name, description, address, city, lat, lng, is_open
	`, owner, name, desc, address, strings.TrimSpace(city), lat, lng).Scan(
		&x.ID, &x.OwnerUserID, &x.Name, &x.Description, &x.Address, &x.City, &x.Lat, &x.Lng, &x.IsOpen,
	)
	if err != nil {
		return nil, err
	}
	return &x, nil
}

func (r *MarketplaceRepository) UpdateRestaurantProfile(ctx context.Context, owner int64, name, desc, address, city string, lat, lng float64) (*Restaurant, error) {
	var x Restaurant
	err := r.DB.QueryRow(ctx, `
		UPDATE restaurant_profiles
		SET name = $2, description = $3, address = $4, city = $5, lat = $6, lng = $7, updated_at = NOW()
		WHERE owner_user_id = $1
		RETURNING id, owner_user_id, name, description, address, city, lat, lng, is_open
	`, owner, name, desc, address, strings.TrimSpace(city), lat, lng).Scan(
		&x.ID, &x.OwnerUserID, &x.Name, &x.Description, &x.Address, &x.City, &x.Lat, &x.Lng, &x.IsOpen,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &x, err
}

func (r *MarketplaceRepository) OwnRestaurant(ctx context.Context, owner int64) (*Restaurant, error) {
	var x Restaurant
	err := r.DB.QueryRow(ctx, `
		SELECT id, owner_user_id, name, description, address, city, lat, lng, is_open
		FROM restaurant_profiles
		WHERE owner_user_id = $1
	`, owner).Scan(&x.ID, &x.OwnerUserID, &x.Name, &x.Description, &x.Address, &x.City, &x.Lat, &x.Lng, &x.IsOpen)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &x, err
}

func (r *MarketplaceRepository) SetRestaurantOpen(ctx context.Context, owner int64, open bool) error {
	tag, err := r.DB.Exec(ctx, `UPDATE restaurant_profiles SET is_open = $1, updated_at = NOW() WHERE owner_user_id = $2`, open, owner)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

func (r *MarketplaceRepository) AddProduct(ctx context.Context, owner int64, p Product) (*Product, error) {
	var x Product
	err := r.DB.QueryRow(ctx, `
		INSERT INTO products (restaurant_id, name, description, category, price, image_url)
		SELECT id, $2, $3, $4, $5, $6 FROM restaurant_profiles WHERE owner_user_id = $1
		RETURNING id, restaurant_id, name, description, category, price::text, image_url, is_available
	`, owner, p.Name, p.Description, p.Category, p.Price, p.ImageURL).Scan(
		&x.ID, &x.RestaurantID, &x.Name, &x.Description, &x.Category, &x.Price, &x.ImageURL, &x.IsAvailable,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &x, err
}

func (r *MarketplaceRepository) ListOwnProducts(ctx context.Context, owner int64) ([]Product, error) {
	rows, err := r.DB.Query(ctx, `
		SELECT p.id, p.restaurant_id, p.name, p.description, p.category, p.price::text, p.image_url, p.is_available
		FROM products p
		JOIN restaurant_profiles rp ON rp.id = p.restaurant_id
		WHERE rp.owner_user_id = $1
		ORDER BY p.id
	`, owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Product{}
	for rows.Next() {
		var p Product
		if err = rows.Scan(&p.ID, &p.RestaurantID, &p.Name, &p.Description, &p.Category, &p.Price, &p.ImageURL, &p.IsAvailable); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (r *MarketplaceRepository) UpdateProduct(ctx context.Context, owner, id int64, p Product) error {
	tag, err := r.DB.Exec(ctx, `
		UPDATE products p
		SET name = $1, description = $2, category = $3, price = $4, image_url = $5, updated_at = NOW()
		FROM restaurant_profiles rp
		WHERE p.restaurant_id = rp.id AND rp.owner_user_id = $6 AND p.id = $7
	`, p.Name, p.Description, p.Category, p.Price, p.ImageURL, owner, id)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

func (r *MarketplaceRepository) SetProductAvailable(ctx context.Context, owner, id int64, available bool) error {
	tag, err := r.DB.Exec(ctx, `
		UPDATE products p
		SET is_available = $1, updated_at = NOW()
		FROM restaurant_profiles rp
		WHERE p.restaurant_id = rp.id AND rp.owner_user_id = $2 AND p.id = $3
	`, available, owner, id)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

func (r *MarketplaceRepository) DeleteProduct(ctx context.Context, owner, id int64) error {
	tag, err := r.DB.Exec(ctx, `
		DELETE FROM products p
		USING restaurant_profiles rp
		WHERE p.restaurant_id = rp.id AND rp.owner_user_id = $1 AND p.id = $2
	`, owner, id)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

func (r *MarketplaceRepository) ListRestaurants(ctx context.Context, city string) ([]Restaurant, error) {
	city = strings.TrimSpace(city)
	var rows pgx.Rows
	var err error
	if city != "" {
		rows, err = r.DB.Query(ctx, `
			SELECT id, name, description, address, city, lat, lng, is_open
			FROM restaurant_profiles
			WHERE is_open = true AND LOWER(city) = LOWER($1)
			ORDER BY name
		`, city)
	} else {
		rows, err = r.DB.Query(ctx, `
			SELECT id, name, description, address, city, lat, lng, is_open
			FROM restaurant_profiles
			WHERE is_open = true
			ORDER BY name
		`)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Restaurant{}
	for rows.Next() {
		var x Restaurant
		if err = rows.Scan(&x.ID, &x.Name, &x.Description, &x.Address, &x.City, &x.Lat, &x.Lng, &x.IsOpen); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

func (r *MarketplaceRepository) ListProducts(ctx context.Context, rid int64) ([]Product, error) {
	rows, err := r.DB.Query(ctx, `
		SELECT p.id, p.restaurant_id, p.name, p.description, p.category, p.price::text, p.image_url, p.is_available
		FROM products p
		JOIN restaurant_profiles r ON r.id = p.restaurant_id
		WHERE p.restaurant_id = $1 AND r.is_open = true AND p.is_available = true
		ORDER BY p.category, p.name
	`, rid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Product{}
	for rows.Next() {
		var p Product
		if err = rows.Scan(&p.ID, &p.RestaurantID, &p.Name, &p.Description, &p.Category, &p.Price, &p.ImageURL, &p.IsAvailable); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (r *MarketplaceRepository) AddCartItem(ctx context.Context, customer, pid int64, qty int) error {
	tx, err := r.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var productRestID int64
	err = tx.QueryRow(ctx, `
		SELECT p.restaurant_id
		FROM products p
		JOIN restaurant_profiles r ON r.id = p.restaurant_id
		WHERE p.id = $1 AND p.is_available = true AND r.is_open = true
	`, pid).Scan(&productRestID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrUnavailable
	}
	if err != nil {
		return err
	}
	var cartID int64
	var existingRestID *int64
	err = tx.QueryRow(ctx, `
		INSERT INTO carts (customer_id, restaurant_id)
		VALUES ($1, $2)
		ON CONFLICT (customer_id) DO UPDATE SET updated_at = NOW()
		RETURNING id, restaurant_id
	`, customer, productRestID).Scan(&cartID, &existingRestID)
	if err != nil {
		return err
	}
	if existingRestID != nil {
		var lockedRestID *int64
		if err = tx.QueryRow(ctx, `SELECT restaurant_id FROM carts WHERE id = $1 FOR UPDATE`, cartID).Scan(&lockedRestID); err != nil {
			return err
		}
		if lockedRestID != nil && *lockedRestID != productRestID {
			return fmt.Errorf("cart already contains another restaurant's items: %w", ErrConflict)
		}
		if lockedRestID == nil {
			if _, err = tx.Exec(ctx, `UPDATE carts SET restaurant_id = $1, updated_at = NOW() WHERE id = $2`, productRestID, cartID); err != nil {
				return err
			}
		}
	} else {
		if _, err = tx.Exec(ctx, `UPDATE carts SET restaurant_id = $1, updated_at = NOW() WHERE id = $2`, productRestID, cartID); err != nil {
			return err
		}
	}
	if _, err = tx.Exec(ctx, `
		INSERT INTO cart_items (cart_id, product_id, quantity)
		VALUES ($1, $2, $3)
		ON CONFLICT (cart_id, product_id) DO UPDATE SET quantity = cart_items.quantity + EXCLUDED.quantity
	`, cartID, pid, qty); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (r *MarketplaceRepository) GetCart(ctx context.Context, customer int64) ([]CartItem, error) {
	rows, err := r.DB.Query(ctx, `
		SELECT ci.id, p.id, p.name, p.price::text, ci.quantity, p.restaurant_id
		FROM carts c
		JOIN cart_items ci ON ci.cart_id = c.id
		JOIN products p ON p.id = ci.product_id
		WHERE c.customer_id = $1
		ORDER BY ci.id
	`, customer)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CartItem{}
	for rows.Next() {
		var x CartItem
		if err = rows.Scan(&x.ID, &x.ProductID, &x.Name, &x.Price, &x.Quantity, &x.RestaurantID); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

func (r *MarketplaceRepository) UpdateCartQty(ctx context.Context, customer, item int64, qty int) error {
	tag, err := r.DB.Exec(ctx, `
		UPDATE cart_items ci
		SET quantity = $1
		FROM carts c
		WHERE ci.cart_id = c.id AND c.customer_id = $2 AND ci.id = $3
	`, qty, customer, item)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

func (r *MarketplaceRepository) RemoveCartItem(ctx context.Context, customer, item int64) error {
	tx, err := r.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `
		DELETE FROM cart_items ci
		USING carts c
		WHERE ci.cart_id = c.id AND c.customer_id = $1 AND ci.id = $2
	`, customer, item)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	if _, err = tx.Exec(ctx, `
		UPDATE carts c
		SET restaurant_id = NULL, updated_at = NOW()
		WHERE c.customer_id = $1 AND NOT EXISTS (SELECT 1 FROM cart_items ci WHERE ci.cart_id = c.id)
	`, customer); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (r *MarketplaceRepository) Checkout(ctx context.Context, customer int64, key string, input CheckoutInput) (*Order, bool, error) {
	if len(input.Items) == 0 {
		return nil, false, fmt.Errorf("items must not be empty")
	}
	canonical := append([]CheckoutItem(nil), input.Items...)
	for i := 0; i < len(canonical); i++ {
		for j := i + 1; j < len(canonical); j++ {
			if canonical[j].ProductID < canonical[i].ProductID {
				canonical[i], canonical[j] = canonical[j], canonical[i]
			}
		}
	}
	var b strings.Builder
	for _, it := range canonical {
		fmt.Fprintf(&b, "%d:%d;", it.ProductID, it.Quantity)
	}
	sum := sha256.Sum256([]byte(b.String()))
	hash := hex.EncodeToString(sum[:])

	tx, err := r.DB.Begin(ctx)
	if err != nil {
		return nil, false, err
	}
	defer tx.Rollback(ctx)

	existing, storedHash, err := scanOrderByIdempotency(ctx, tx, customer, key)
	if err == nil {
		if storedHash != hash {
			return nil, false, ErrIdempotencyMismatch
		}
		return existing, true, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return nil, false, err
	}

	pids := productIDs(input.Items)
	qtys := quantities(input.Items)

	rows, err := tx.Query(ctx, `
		SELECT p.id, p.name, p.price::text, p.restaurant_id, rp.city, rp.lat, rp.lng
		FROM products p
		JOIN restaurant_profiles rp ON rp.id = p.restaurant_id
		WHERE p.id = ANY($1::bigint[]) AND p.is_available = true AND rp.is_open = true
		ORDER BY p.id
		FOR UPDATE OF p
	`, pids)
	if err != nil {
		return nil, false, err
	}

	type snap struct {
		id          int64
		name, price string
		rid         int64
		city        string
		lat, lng    float64
	}
	snaps := map[int64]snap{}
	var rid int64
	var restCity string
	var restLat, restLng float64
	for rows.Next() {
		var s snap
		if err = rows.Scan(&s.id, &s.name, &s.price, &s.rid, &s.city, &s.lat, &s.lng); err != nil {
			rows.Close()
			return nil, false, err
		}
		if rid == 0 {
			rid = s.rid
			restCity = s.city
			restLat = s.lat
			restLng = s.lng
		} else if s.rid != rid {
			rows.Close()
			return nil, false, fmt.Errorf("all order items must belong to one restaurant")
		}
		snaps[s.id] = s
	}
	rows.Close()

	if len(snaps) != len(input.Items) {
		return nil, false, ErrUnavailable
	}

	var total string
	err = tx.QueryRow(ctx, `
		SELECT SUM(p.price * input.quantity)::numeric(12,2)::text
		FROM (SELECT unnest($1::bigint[]) AS product_id, unnest($2::int[]) AS quantity) input
		JOIN products p ON p.id = input.product_id
	`, pids, qtys).Scan(&total)
	if err != nil {
		return nil, false, err
	}

	deliveryCity := strings.TrimSpace(input.DeliveryCity)
	if deliveryCity == "" {
		deliveryCity = restCity
	}
	deliveryLat := input.DeliveryLat
	deliveryLng := input.DeliveryLng
	if deliveryLat == nil || deliveryLng == nil {
		var uLat, uLng *float64
		_ = tx.QueryRow(ctx, `SELECT lat, lng FROM users WHERE id = $1`, customer).Scan(&uLat, &uLng)
		if deliveryLat == nil {
			if uLat != nil {
				deliveryLat = uLat
			} else {
				v := restLat
				deliveryLat = &v
			}
		}
		if deliveryLng == nil {
			if uLng != nil {
				deliveryLng = uLng
			} else {
				v := restLng
				deliveryLng = &v
			}
		}
	}

	var orderID int64
	err = tx.QueryRow(ctx, `
		INSERT INTO orders (
			customer_id, restaurant_id, idempotency_key, request_hash, total_amount,
			delivery_address, delivery_city, delivery_lat, delivery_lng
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		ON CONFLICT (customer_id, idempotency_key) DO NOTHING
		RETURNING id
	`, customer, rid, key, hash, total, strings.TrimSpace(input.DeliveryAddress), deliveryCity, deliveryLat, deliveryLng).Scan(&orderID)

	if errors.Is(err, pgx.ErrNoRows) {
		existing, storedHash, err = scanOrderByIdempotency(ctx, tx, customer, key)
		if err != nil {
			return nil, false, err
		}
		if storedHash != hash {
			return nil, false, ErrIdempotencyMismatch
		}
		if err = tx.Commit(ctx); err != nil {
			return nil, false, err
		}
		return existing, true, nil
	}
	if err != nil {
		return nil, false, err
	}

	for _, it := range input.Items {
		s := snaps[it.ProductID]
		if _, err = tx.Exec(ctx, `
			INSERT INTO order_items (order_id, product_id, product_name, unit_price, quantity, line_total)
			VALUES ($1, $2, $3, $4::numeric, $5::int, $4::numeric * $5::int)
		`, orderID, it.ProductID, s.name, s.price, it.Quantity); err != nil {
			return nil, false, err
		}
	}

	if _, err = tx.Exec(ctx, `
		INSERT INTO order_status_history (order_id, old_status, new_status, changed_by, note)
		VALUES ($1, NULL, 'PLACED', $2, 'Order created')
	`, orderID, customer); err != nil {
		return nil, false, err
	}

	if _, err = tx.Exec(ctx, `DELETE FROM cart_items ci USING carts c WHERE ci.cart_id = c.id AND c.customer_id = $1`, customer); err != nil {
		return nil, false, err
	}
	if _, err = tx.Exec(ctx, `UPDATE carts SET restaurant_id = NULL, updated_at = NOW() WHERE customer_id = $1`, customer); err != nil {
		return nil, false, err
	}

	order, err := scanOrderTx(ctx, tx, orderID)
	if err != nil {
		return nil, false, err
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, false, err
	}
	return order, false, nil
}

func scanOrderByIdempotency(ctx context.Context, tx pgx.Tx, customer int64, key string) (*Order, string, error) {
	var o Order
	var hash string
	err := tx.QueryRow(ctx, `
		SELECT o.id, o.customer_id, o.restaurant_id, o.assigned_rider_id, o.status, o.payment_status,
			o.total_amount::text, o.surge_multiplier::float8, o.delivery_address, o.delivery_city,
			o.delivery_lat, o.delivery_lng, rp.lat, rp.lng, o.delay_reason,
			o.accepted_at, o.ready_at, o.dispatched_at, o.picked_up_at, o.delivered_at, o.cancelled_at,
			o.created_at, o.updated_at, o.request_hash
		FROM orders o
		JOIN restaurant_profiles rp ON rp.id = o.restaurant_id
		WHERE o.customer_id = $1 AND o.idempotency_key = $2
	`, customer, key).Scan(
		&o.ID, &o.CustomerID, &o.RestaurantID, &o.AssignedRiderID, &o.Status, &o.PaymentStatus,
		&o.Total, &o.SurgeMultiplier, &o.DeliveryAddress, &o.DeliveryCity,
		&o.DeliveryLat, &o.DeliveryLng, &o.RestaurantLat, &o.RestaurantLng, &o.DelayReason,
		&o.AcceptedAt, &o.ReadyAt, &o.DispatchedAt, &o.PickedUpAt, &o.DeliveredAt, &o.CancelledAt,
		&o.CreatedAt, &o.UpdatedAt, &hash,
	)
	if err != nil {
		return nil, "", err
	}
	return &o, hash, nil
}

func scanOrderTx(ctx context.Context, tx pgx.Tx, orderID int64) (*Order, error) {
	var o Order
	err := tx.QueryRow(ctx, `
		SELECT o.id, o.customer_id, o.restaurant_id, o.assigned_rider_id, o.status, o.payment_status,
			o.total_amount::text, o.surge_multiplier::float8, o.delivery_address, o.delivery_city,
			o.delivery_lat, o.delivery_lng, rp.lat, rp.lng, o.delay_reason,
			o.accepted_at, o.ready_at, o.dispatched_at, o.picked_up_at, o.delivered_at, o.cancelled_at,
			o.created_at, o.updated_at
		FROM orders o
		JOIN restaurant_profiles rp ON rp.id = o.restaurant_id
		WHERE o.id = $1
	`, orderID).Scan(
		&o.ID, &o.CustomerID, &o.RestaurantID, &o.AssignedRiderID, &o.Status, &o.PaymentStatus,
		&o.Total, &o.SurgeMultiplier, &o.DeliveryAddress, &o.DeliveryCity,
		&o.DeliveryLat, &o.DeliveryLng, &o.RestaurantLat, &o.RestaurantLng, &o.DelayReason,
		&o.AcceptedAt, &o.ReadyAt, &o.DispatchedAt, &o.PickedUpAt, &o.DeliveredAt, &o.CancelledAt,
		&o.CreatedAt, &o.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	return &o, nil
}

func productIDs(items []CheckoutItem) []int64 {
	a := make([]int64, len(items))
	for i, x := range items {
		a[i] = x.ProductID
	}
	return a
}

func quantities(items []CheckoutItem) []int {
	a := make([]int, len(items))
	for i, x := range items {
		a[i] = x.Quantity
	}
	return a
}

func (r *MarketplaceRepository) ChangeOrderStatus(ctx context.Context, orderID, actor int64, role string, next models.OrderStatus, reason string, initialRadiusKm float64) (*Order, bool, error) {
	tx, err := r.DB.Begin(ctx)
	if err != nil {
		return nil, false, err
	}
	defer tx.Rollback(ctx)

	var current models.OrderStatus
	var paymentStatus models.PaymentStatus
	var customer, rid int64
	var assigned *int64
	err = tx.QueryRow(ctx, `
		SELECT status, payment_status, customer_id, restaurant_id, assigned_rider_id
		FROM orders
		WHERE id = $1
		FOR UPDATE
	`, orderID).Scan(&current, &paymentStatus, &customer, &rid, &assigned)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, ErrNotFound
	}
	if err != nil {
		return nil, false, err
	}

	if next == models.OrderCancelled {
		if role == "customer" && actor != customer {
			return nil, false, ErrNotFound
		}
		if role == "restaurant" {
			var owner int64
			if err = tx.QueryRow(ctx, `SELECT owner_user_id FROM restaurant_profiles WHERE id = $1`, rid).Scan(&owner); err != nil {
				return nil, false, err
			}
			if owner != actor {
				return nil, false, ErrNotFound
			}
		}
		if role != "customer" && role != "restaurant" && role != "admin" {
			return nil, false, fmt.Errorf("%w: role cannot cancel order", ErrForbidden)
		}
	} else {
		switch next {
		case models.OrderAccepted, models.OrderReady:
			if role != "restaurant" && role != "admin" {
				return nil, false, fmt.Errorf("%w: only restaurant or admin can perform this transition", ErrForbidden)
			}
			if role == "restaurant" {
				var owner int64
				if err = tx.QueryRow(ctx, `SELECT owner_user_id FROM restaurant_profiles WHERE id = $1`, rid).Scan(&owner); err != nil {
					return nil, false, err
				}
				if owner != actor {
					return nil, false, ErrNotFound
				}
			}
		case models.OrderPickedUp, models.OrderDelivered:
			if role != "rider" && role != "admin" {
				return nil, false, fmt.Errorf("%w: only rider or admin can perform this transition", ErrForbidden)
			}
			if role == "rider" && (assigned == nil || *assigned != actor) {
				return nil, false, fmt.Errorf("%w: order is not assigned to this rider", ErrForbidden)
			}
		default:
			return nil, false, ErrInvalidTransition
		}
	}

	if !models.IsValidTransition(current, next) {
		return nil, false, ErrInvalidTransition
	}

	if next == models.OrderAccepted && paymentStatus != models.PaymentPaid {
		return nil, false, ErrPaymentRequired
	}

	shouldDispatch := false
	switch next {
	case models.OrderAccepted:
		_, err = tx.Exec(ctx, `
			UPDATE orders
			SET status = $1, accepted_at = NOW(), delay_reason = 'none', updated_at = NOW()
			WHERE id = $2
		`, next, orderID)
	case models.OrderReady:
		_, err = tx.Exec(ctx, `
			UPDATE orders
			SET status = $1, ready_at = NOW(), updated_at = NOW()
			WHERE id = $2
		`, next, orderID)
		if err == nil && assigned == nil {
			shouldDispatch = true
			if initialRadiusKm <= 0 {
				initialRadiusKm = 5.0
			}
			_, err = tx.Exec(ctx, `
				INSERT INTO dispatch_jobs (order_id, status, current_radius_km, next_attempt_at, updated_at)
				VALUES ($1, 'QUEUED', $2, NOW(), NOW())
				ON CONFLICT (order_id) DO UPDATE
				SET status = 'QUEUED', current_radius_km = $2, next_attempt_at = NOW(), updated_at = NOW()
			`, orderID, initialRadiusKm)
		}
	case models.OrderPickedUp:
		_, err = tx.Exec(ctx, `
			UPDATE orders
			SET status = $1, picked_up_at = NOW(), updated_at = NOW()
			WHERE id = $2
		`, next, orderID)
	case models.OrderDelivered:
		_, err = tx.Exec(ctx, `
			UPDATE orders
			SET status = $1, delivered_at = NOW(), delay_reason = 'none', updated_at = NOW()
			WHERE id = $2
		`, next, orderID)
		if err == nil && assigned != nil {
			_, err = tx.Exec(ctx, `
				UPDATE rider_profiles
				SET active_orders = GREATEST(active_orders - 1, 0), updated_at = NOW()
				WHERE user_id = $1
			`, *assigned)
		}
	case models.OrderCancelled:
		_, err = tx.Exec(ctx, `
			UPDATE orders
			SET status = $1, cancellation_reason = $2, cancelled_at = NOW(), delay_reason = $3, updated_at = NOW()
			WHERE id = $4
		`, next, reason, models.DelayOrderCancelled, orderID)
		if err == nil {
			_, err = tx.Exec(ctx, `
				UPDATE dispatch_jobs SET status = 'CANCELLED', updated_at = NOW() WHERE order_id = $1
			`, orderID)
		}
		if err == nil {
			_, err = tx.Exec(ctx, `
				UPDATE dispatch_offers SET status = 'SUPERSEDED', responded_at = NOW()
				WHERE order_id = $1 AND status = 'PENDING'
			`, orderID)
		}
		if err == nil && assigned != nil {
			_, err = tx.Exec(ctx, `
				UPDATE rider_profiles
				SET active_orders = GREATEST(active_orders - 1, 0), updated_at = NOW()
				WHERE user_id = $1
			`, *assigned)
		}
	}
	if err != nil {
		return nil, false, err
	}

	if _, err = tx.Exec(ctx, `
		INSERT INTO order_status_history (order_id, old_status, new_status, changed_by, note)
		VALUES ($1, $2, $3, $4, $5)
	`, orderID, current, next, actor, reason); err != nil {
		return nil, false, err
	}

	order, err := scanOrderTx(ctx, tx, orderID)
	if err != nil {
		return nil, false, err
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, false, err
	}
	return order, shouldDispatch, nil
}

func (r *MarketplaceRepository) GetOrder(ctx context.Context, id, actor int64, role string) (*Order, error) {
	query := `
		SELECT o.id, o.customer_id, o.restaurant_id, o.assigned_rider_id, o.status, o.payment_status,
			o.total_amount::text, o.surge_multiplier::float8, o.delivery_address, o.delivery_city,
			o.delivery_lat, o.delivery_lng, rp.lat, rp.lng, o.delay_reason,
			o.accepted_at, o.ready_at, o.dispatched_at, o.picked_up_at, o.delivered_at, o.cancelled_at,
			o.created_at, o.updated_at
		FROM orders o
		JOIN restaurant_profiles rp ON rp.id = o.restaurant_id
		WHERE o.id = $1
	`
	args := []any{id}
	switch role {
	case "customer":
		query += ` AND o.customer_id = $2`
		args = append(args, actor)
	case "restaurant":
		query += ` AND o.restaurant_id = (SELECT id FROM restaurant_profiles WHERE owner_user_id = $2)`
		args = append(args, actor)
	case "rider":
		query += ` AND o.assigned_rider_id = $2`
		args = append(args, actor)
	case "admin":
	default:
		return nil, ErrForbidden
	}

	var o Order
	err := r.DB.QueryRow(ctx, query, args...).Scan(
		&o.ID, &o.CustomerID, &o.RestaurantID, &o.AssignedRiderID, &o.Status, &o.PaymentStatus,
		&o.Total, &o.SurgeMultiplier, &o.DeliveryAddress, &o.DeliveryCity,
		&o.DeliveryLat, &o.DeliveryLng, &o.RestaurantLat, &o.RestaurantLng, &o.DelayReason,
		&o.AcceptedAt, &o.ReadyAt, &o.DispatchedAt, &o.PickedUpAt, &o.DeliveredAt, &o.CancelledAt,
		&o.CreatedAt, &o.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &o, nil
}

func (r *MarketplaceRepository) GetOrderHistory(ctx context.Context, orderID int64) ([]OrderHistoryEntry, error) {
	rows, err := r.DB.Query(ctx, `
		SELECT id, order_id, old_status, new_status, changed_by, note, created_at
		FROM order_status_history
		WHERE order_id = $1
		ORDER BY created_at ASC, id ASC
	`, orderID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []OrderHistoryEntry{}
	for rows.Next() {
		var e OrderHistoryEntry
		if err = rows.Scan(&e.ID, &e.OrderID, &e.OldStatus, &e.NewStatus, &e.ChangedBy, &e.Note, &e.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (r *MarketplaceRepository) AssignRider(ctx context.Context, orderID, actor, riderID int64, role string) error {
	tx, err := r.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	var rid int64
	var status models.OrderStatus
	var existingRider *int64
	err = tx.QueryRow(ctx, `
		SELECT restaurant_id, status, assigned_rider_id
		FROM orders
		WHERE id = $1
		FOR UPDATE
	`, orderID).Scan(&rid, &status, &existingRider)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if existingRider != nil {
		return ErrConflict
	}
	if status != models.OrderReady && status != models.OrderAccepted {
		return ErrInvalidTransition
	}
	if role == "restaurant" {
		var owner int64
		if err = tx.QueryRow(ctx, `SELECT owner_user_id FROM restaurant_profiles WHERE id = $1`, rid).Scan(&owner); err != nil {
			return err
		}
		if owner != actor {
			return ErrNotFound
		}
	}

	var capacity, activeOrders int
	err = tx.QueryRow(ctx, `
		SELECT capacity, active_orders
		FROM rider_profiles
		WHERE user_id = $1
		FOR UPDATE
	`, riderID).Scan(&capacity, &activeOrders)
	if errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("rider profile not found: %w", ErrNotFound)
	}
	if err != nil {
		return err
	}
	if activeOrders >= capacity {
		return ErrConflict
	}

	if _, err = tx.Exec(ctx, `
		UPDATE orders SET assigned_rider_id = $1, dispatched_at = NOW(), updated_at = NOW() WHERE id = $2
	`, riderID, orderID); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `
		UPDATE rider_profiles SET active_orders = active_orders + 1, updated_at = NOW() WHERE user_id = $1
	`, riderID); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `
		UPDATE dispatch_jobs SET status = 'ASSIGNED', updated_at = NOW() WHERE order_id = $1
	`, orderID); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `
		UPDATE dispatch_offers SET status = 'SUPERSEDED', responded_at = NOW()
		WHERE order_id = $1 AND status = 'PENDING'
	`, orderID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (r *MarketplaceRepository) UpdateOrderDelayReason(ctx context.Context, orderID int64, reason string) error {
	_, err := r.DB.Exec(ctx, `UPDATE orders SET delay_reason = $1, updated_at = NOW() WHERE id = $2`, reason, orderID)
	return err
}

func (r *MarketplaceRepository) ListDelayedOrders(ctx context.Context, limit int) ([]Order, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := r.DB.Query(ctx, `
		SELECT o.id, o.customer_id, o.restaurant_id, o.assigned_rider_id, o.status, o.payment_status,
			o.total_amount::text, o.surge_multiplier::float8, o.delivery_address, o.delivery_city,
			o.delivery_lat, o.delivery_lng, rp.lat, rp.lng, o.delay_reason,
			o.accepted_at, o.ready_at, o.dispatched_at, o.picked_up_at, o.delivered_at, o.cancelled_at,
			o.created_at, o.updated_at
		FROM orders o
		JOIN restaurant_profiles rp ON rp.id = o.restaurant_id
		WHERE o.delay_reason <> 'none' AND o.status NOT IN ('DELIVERED', 'CANCELLED')
		ORDER BY o.created_at ASC
		LIMIT $1
	`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Order{}
	for rows.Next() {
		var o Order
		if err = rows.Scan(
			&o.ID, &o.CustomerID, &o.RestaurantID, &o.AssignedRiderID, &o.Status, &o.PaymentStatus,
			&o.Total, &o.SurgeMultiplier, &o.DeliveryAddress, &o.DeliveryCity,
			&o.DeliveryLat, &o.DeliveryLng, &o.RestaurantLat, &o.RestaurantLng, &o.DelayReason,
			&o.AcceptedAt, &o.ReadyAt, &o.DispatchedAt, &o.PickedUpAt, &o.DeliveredAt, &o.CancelledAt,
			&o.CreatedAt, &o.UpdatedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}
