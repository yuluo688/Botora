package appsecret

import (
	"crypto/aes"
	"crypto/cipher"
	"errors"
	"io"
	"os"
)

const (
	KeyFilename     = ".application-key"
	ApplicationAAD  = "botora/application_v1"
	ChatGPTOAuthAAD = "botora/chatgpt_oauth_v1"
)

func ReadKey(path string) ([32]byte, error) {
	var key [32]byte
	f, err := os.Open(path)
	if err != nil {
		return key, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != int64(len(key)) || (os.PathSeparator == '/' && info.Mode().Perm()&0077 != 0) {
		return key, errors.New("无有效的应用设置本地密钥")
	}
	if _, err := io.ReadFull(f, key[:]); err != nil {
		clear(key[:])
		return key, err
	}
	return key, nil
}

func ReadCipher(path string) (cipher.AEAD, error) {
	key, err := ReadKey(path)
	if err != nil {
		return nil, err
	}
	defer clear(key[:])
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}

func WebsiteLoginAAD(id, loginURL string) []byte {
	return []byte("botora/website-login/v2\x00" + id + "\x00" + loginURL)
}
