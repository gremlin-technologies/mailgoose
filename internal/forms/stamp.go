package forms

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"strconv"
	"strings"
	"time"
)

// ErrBadStamp means a form timestamp that this form didn't sign.
var ErrBadStamp = errors.New("the form's timestamp isn't valid")

// Stamp signs a time for a form: "<unix seconds>.<signature>". It goes in
// the embed code's hidden _mg_ts field, so a submission (MG-36) can tell it
// came from this form's own embed code, and when that was made.
func Stamp(key []byte, formID string, t time.Time) string {
	unix := strconv.FormatInt(t.Unix(), 10)
	return unix + "." + sign(key, formID, unix)
}

// HostedStamp signs a time for the form's hosted page (MG-155), made as
// the page loads. It looks like Stamp's, but its signature also says it
// came from the page, so a signup through it can be counted as hosted and
// no embed code can claim to be the page.
func HostedStamp(key []byte, formID string, t time.Time) string {
	unix := strconv.FormatInt(t.Unix(), 10)
	return unix + "." + sign(key, formID, unix+hostedMark)
}

// hostedMark is what a hosted page's stamp signs after the time.
const hostedMark = "\x00hosted"

// Stamped is what a valid stamp says.
type Stamped struct {
	// At is the time it signed.
	At time.Time
	// Hosted is true for a stamp the form's hosted page made.
	Hosted bool
}

// CheckStamp returns the time a stamp signed, or ErrBadStamp when the form
// didn't sign it.
func CheckStamp(key []byte, formID, stamp string) (time.Time, error) {
	st, err := ReadStamp(key, formID, stamp)
	return st.At, err
}

// ReadStamp checks a stamp from the embed code or the hosted page, and
// says which it was; ErrBadStamp when the form signed neither.
func ReadStamp(key []byte, formID, stamp string) (Stamped, error) {
	unix, sig, ok := strings.Cut(stamp, ".")
	if !ok {
		return Stamped{}, ErrBadStamp
	}
	secs, err := strconv.ParseInt(unix, 10, 64)
	if err != nil || secs < 0 {
		return Stamped{}, ErrBadStamp
	}
	switch {
	case hmac.Equal([]byte(sig), []byte(sign(key, formID, unix))):
		return Stamped{At: time.Unix(secs, 0)}, nil
	case hmac.Equal([]byte(sig), []byte(sign(key, formID, unix+hostedMark))):
		return Stamped{At: time.Unix(secs, 0), Hosted: true}, nil
	}
	return Stamped{}, ErrBadStamp
}

func sign(key []byte, formID, unix string) string {
	m := hmac.New(sha256.New, key)
	m.Write([]byte("mailgoose-form-stamp\x00" + formID + "\x00" + unix))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}
