package repositories

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"tomato/models"
)

type PaymentRepository struct {
	DB *pgxpool.Pool
}

type PaymentEventInput struct {
	Provider          string
	EventID           string
	EventType         string
	OrderID           *int64
	Amount            *string
	Signature         string
	RawPayload        []byte
	RazorpayOrderID   string
	RazorpayPaymentID string
	TargetStatus      models.PaymentStatus
}

func (r *PaymentRepository) ProcessPaymentEvent(ctx context.Context, in PaymentEventInput) (duplicate bool, updatedOrder *Order, err error) {
	tx, err := r.DB.Begin(ctx)
	if err != nil {
		return false, nil, err
	}
	defer tx.Rollback(ctx)

	orderID := in.OrderID
	if orderID == nil && in.RazorpayOrderID != "" {
		var resolved int64
		qErr := tx.QueryRow(ctx, `SELECT id FROM orders WHERE razorpay_order_id = $1`, in.RazorpayOrderID).Scan(&resolved)
		if qErr == nil {
			orderID = &resolved
		}
	}

	tag, err := tx.Exec(ctx, `
		INSERT INTO payment_events (provider, event_id, event_type, order_id, amount, signature, payload)
		VALUES ($1, $2, $3, $4, $5::numeric, $6, $7::jsonb)
		ON CONFLICT (provider, event_id) DO NOTHING
	`, in.Provider, in.EventID, in.EventType, orderID, in.Amount, in.Signature, string(in.RawPayload))
	if err != nil {
		return false, nil, err
	}
	if tag.RowsAffected() == 0 {
		return true, nil, nil
	}

	if orderID != nil && in.TargetStatus != "" {
		var current models.PaymentStatus
		err = tx.QueryRow(ctx, `SELECT payment_status FROM orders WHERE id = $1 FOR UPDATE`, *orderID).Scan(&current)
		if errors.Is(err, pgx.ErrNoRows) {
			if err = tx.Commit(ctx); err != nil {
				return false, nil, err
			}
			return false, nil, ErrNotFound
		}
		if err != nil {
			return false, nil, err
		}

		apply := true
		if current == models.PaymentPaid && in.TargetStatus == models.PaymentFailed {
			apply = false
		}
		if apply {
			if _, err = tx.Exec(ctx, `
				UPDATE orders
				SET payment_status = $1::text,
					razorpay_order_id = COALESCE(NULLIF($2, ''), razorpay_order_id),
					razorpay_payment_id = COALESCE(NULLIF($3, ''), razorpay_payment_id),
					delay_reason = CASE WHEN $1::text = 'PAID' AND delay_reason = 'awaiting_payment' THEN 'none' ELSE delay_reason END,
					updated_at = NOW()
				WHERE id = $4
			`, string(in.TargetStatus), in.RazorpayOrderID, in.RazorpayPaymentID, *orderID); err != nil {
				return false, nil, err
			}
		}

		updatedOrder, err = scanOrderTx(ctx, tx, *orderID)
		if err != nil {
			return false, nil, err
		}
	}

	if err = tx.Commit(ctx); err != nil {
		return false, nil, err
	}
	return false, updatedOrder, nil
}

func (r *PaymentRepository) SetRazorpayOrderID(ctx context.Context, orderID int64, razorpayOrderID string) error {
	tag, err := r.DB.Exec(ctx, `
		UPDATE orders SET razorpay_order_id = $1, updated_at = NOW() WHERE id = $2
	`, razorpayOrderID, orderID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
