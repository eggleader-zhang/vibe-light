package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"io"

	"crypto/sha256"
	"golang.org/x/crypto/hkdf"
)

var (
	ErrMasterKey = errors.New("必须配置凭据加密主密钥")
	ErrEnvelope  = errors.New("凭据信封处理失败")
)

type Envelope struct {
	aead cipher.AEAD
}

func New(masterKey string) (*Envelope, error) {
	if masterKey == "" {
		return nil, ErrMasterKey
	}
	var key [32]byte
	defer clear(key[:])
	reader := hkdf.New(sha256.New, []byte(masterKey), nil, []byte("home-hub-cloud/credential-envelope/v1"))
	if _, err := io.ReadFull(reader, key[:]); err != nil {
		return nil, ErrEnvelope
	}
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, ErrEnvelope
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, ErrEnvelope
	}
	return &Envelope{aead: aead}, nil
}

func (e *Envelope) Seal(plaintext []byte, aad string) (nonce, ciphertext []byte, err error) {
	nonce = make([]byte, e.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, nil, ErrEnvelope
	}
	return nonce, e.aead.Seal(nil, nonce, plaintext, []byte(aad)), nil
}

func (e *Envelope) Open(nonce, ciphertext []byte, aad string) ([]byte, error) {
	if len(nonce) != e.aead.NonceSize() {
		return nil, ErrEnvelope
	}
	plaintext, err := e.aead.Open(nil, nonce, ciphertext, []byte(aad))
	if err != nil {
		return nil, ErrEnvelope
	}
	return plaintext, nil
}
