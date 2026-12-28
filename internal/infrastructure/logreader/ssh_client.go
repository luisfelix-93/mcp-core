package logreader

import (
	"fmt"
	"golang.org/x/crypto/ssh"
	"time"
)

type SSHConfig struct {
	Host       string // ex: "10.0.0.1:22"
	User       string
	PrivateKey string // "-----BEGIN RSA PRIVATE KEY..."
}

type SSHClient struct {
	config SSHConfig
}

func NewSSHClient(config SSHConfig) *SSHClient {
	return &SSHClient{config: config}
}

func (s *SSHClient) Connect() (*ssh.Client, error) {
	signer, err := ssh.ParsePrivateKey([]byte(s.config.PrivateKey))
	if err != nil {
		return nil, fmt.Errorf("falha ao parsear private key: %w", err)
	}

	conf := &ssh.ClientConfig{
		User: s.config.User,
		Auth: []ssh.AuthMethod{
			ssh.PublicKeys(signer),
		},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(), // Ignorar HostKey no support lab local
		Timeout:         5 * time.Second,
	}

	client, err := ssh.Dial("tcp", s.config.Host, conf)
	if err != nil {
		return nil, fmt.Errorf("falha ao conectar no host ssh %s: %w", s.config.Host, err)
	}

	return client, nil
}
