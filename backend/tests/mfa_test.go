package tests

import (
	"testing"
	"time"

	"arychi-web/backend/internal/services"
)

func TestComputeTOTP_RFC6238(t *testing.T) {
	// RFC 6238 SHA-1 secret "12345678901234567890" -> Base32
	secret := "gezd gnbv gy3t qojq gezd gnbv gy3t qojq"

	code, ok := services.ComputeTOTP(secret, time.Unix(59, 0).UTC())
	if !ok || code != "287082" {
		t.Fatalf("expected 287082 at t=59, got %q (ok=%v)", code, ok)
	}

	code2, ok2 := services.ComputeTOTP(secret, time.Unix(1111111109, 0).UTC())
	if !ok2 || code2 != "081804" {
		t.Fatalf("expected 081804 at t=1111111109, got %q (ok=%v)", code2, ok2)
	}
}

func TestResolveMFAInput(t *testing.T) {
	fixedTime := time.Unix(59, 0).UTC()

	ep, code, auto := services.ResolveMFAInput("733 220", fixedTime)
	if ep != "https://discord.com/api/v9/auth/mfa/totp" || code != "733220" || auto {
		t.Fatalf("unexpected 6-digit resolution: ep=%s code=%s auto=%v", ep, code, auto)
	}

	ep, code, auto = services.ResolveMFAInput("AbCd-1234", fixedTime)
	if ep != "https://discord.com/api/v9/auth/mfa/backup" || code != "abcd1234" || auto {
		t.Fatalf("unexpected backup resolution: ep=%s code=%s auto=%v", ep, code, auto)
	}

	ep, code, auto = services.ResolveMFAInput("GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ", fixedTime)
	if ep != "https://discord.com/api/v9/auth/mfa/totp" || code != "287082" || !auto {
		t.Fatalf("unexpected secret resolution: ep=%s code=%s auto=%v", ep, code, auto)
	}

	ep, code, auto = services.ResolveMFAInput("62pi hikf v2pf j7hv swtb c7i4 dch4 jdl6|337503", time.Unix(1798200480, 0).UTC())
	if ep != "https://discord.com/api/v9/auth/mfa/totp" || code != "591783" || !auto {
		t.Fatalf("unexpected 2fa.live pipe resolution: ep=%s code=%s auto=%v", ep, code, auto)
	}

	ep, code, auto = services.ResolveMFAInput("otpauth://totp/Discord:user?secret=GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ&issuer=Discord", fixedTime)
	if ep != "https://discord.com/api/v9/auth/mfa/totp" || code != "287082" || !auto {
		t.Fatalf("unexpected otpauth resolution: ep=%s code=%s auto=%v", ep, code, auto)
	}
}
