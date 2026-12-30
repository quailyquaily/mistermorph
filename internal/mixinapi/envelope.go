package mixinapi

import "encoding/base64"

// The session envelope of an ENCRYPTED_* message, for code outside this package that must read or
// write one as these credentials' session: the tests of the channel-mixin plugin check what the
// plugin seals and opens against it, both ways.

// EncryptMessageData seals a message's data (base64) for sessions, as the session of c sends it.
func (c Credentials) EncryptMessageData(dataBase64 string, sessions []Session) (string, error) {
	if err := c.validate(); err != nil {
		return "", err
	}
	return encryptMessageData(dataBase64, sessions, c.privateKey)
}

// DecryptMessageData opens an envelope sealed for the session of c and returns the message's data
// in base64.
func (c Credentials) DecryptMessageData(dataBase64 string) (string, error) {
	if err := c.validate(); err != nil {
		return "", err
	}
	return decryptMessageData(dataBase64, c.SessionID, c.privateKey)
}

// SessionPublicKey is the X25519 public key messages for the session of c are sealed with, as
// POST /sessions/fetch gives it: base64, URL-safe and unpadded.
func (c Credentials) SessionPublicKey() (string, error) {
	if err := c.validate(); err != nil {
		return "", err
	}
	_, public, err := curveKeyPair(c.privateKey)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(public), nil
}

// SessionChecksum is the checksum an encrypted message carries of its recipient's sessions, in
// the order given.
func SessionChecksum(sessions []Session) string {
	return sessionChecksum(sessions)
}
