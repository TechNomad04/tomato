package services

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"testing"
	"time"
)

func TestVerifyStandardSignature(t *testing.T) {
	svc := NewPaymentService(nil, "whsec_aiopen_r2_test", 300, "", "", "whsec_aiopen_r2_test")
	body := []byte(`{"id":"evt_1","type":"payment.succeeded","data":{"order_id":1,"amount":250}}`)
	now := time.Unix(1700000000, 0)
	validSig := ComputeStandardSignature("whsec_aiopen_r2_test", now.Unix(), body)
	header := fmt.Sprintf("t=%d,v1=%s", now.Unix(), validSig)

	if err := svc.VerifyStandardSignature(header, body, now); err != nil {
		t.Fatalf("expected valid signature, got %v", err)
	}
	if err := svc.VerifyStandardSignature(header, []byte(`{"tampered":true}`), now); err == nil {
		t.Fatal("expected tampered body to fail signature verification")
	}
	oldHeader := fmt.Sprintf("t=%d,v1=%s", now.Unix()-600, ComputeStandardSignature("whsec_aiopen_r2_test", now.Unix()-600, body))
	if err := svc.VerifyStandardSignature(oldHeader, body, now); err == nil {
		t.Fatal("expected expired timestamp to fail replay check")
	}
	if err := svc.VerifyStandardSignature("t=1700000000,v1=deadbeef", body, now); err == nil {
		t.Fatal("expected forged signature to fail")
	}
}

func TestVerifyRazorpaySignature(t *testing.T) {
	secret := "rzp_whsec_test"
	svc := NewPaymentService(nil, "whsec_aiopen_r2_test", 300, "", "", secret)
	body := []byte(`{"event":"payment.captured"}`)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	sig := hex.EncodeToString(mac.Sum(nil))

	if err := svc.VerifyRazorpaySignature(sig, body); err != nil {
		t.Fatalf("expected valid razorpay signature, got %v", err)
	}
	if err := svc.VerifyRazorpaySignature("001122", body); err == nil {
		t.Fatal("expected invalid razorpay signature to fail")
	}
}
