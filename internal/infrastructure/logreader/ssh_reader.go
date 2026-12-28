package logreader

import (
	"bytes"
	"context"
	"fmt"
	"golang.org/x/crypto/ssh"
	"strings"
)

type SSHLogReader struct {
	sshClient *SSHClient
}

func NewSSHLogReader(config SSHConfig) *SSHLogReader {
	return &SSHLogReader{
		sshClient: NewSSHClient(config),
	}
}

func (r *SSHLogReader) Read(ctx context.Context, pattern string, opts ReadOptions) (*LogContent, error) {
	client, err := r.sshClient.Connect()
	if err != nil {
		return nil, err
	}
	defer client.Close()

	session, err := client.NewSession()
	if err != nil {
		return nil, fmt.Errorf("falha ao abrir sessão ssh: %w", err)
	}
	defer session.Close()

	if opts.MaxLines <= 0 {
		opts.MaxLines = 1000
	}

	// Evita Command Injections RCE simples escapando aspas em sh
	safePattern := strings.ReplaceAll(pattern, "'", "'\\''")
	
	resolveCmd := fmt.Sprintf("ls -1t '%s' 2>/dev/null | head -n 1", safePattern)
	
	fetchDataCmd := ""
	if opts.FilterLevel != "" {
		safeFilter := strings.ReplaceAll(opts.FilterLevel, "'", "'\\''")
		fetchDataCmd = fmt.Sprintf("grep -i '%s' | tail -n %d", safeFilter, opts.MaxLines)
	} else {
		if opts.TailMode {
			fetchDataCmd = fmt.Sprintf("tail -n %d", opts.MaxLines)
		} else {
			fetchDataCmd = fmt.Sprintf("head -n %d", opts.MaxLines)
		}
	}

	fullCmd := fmt.Sprintf(`
		TARGET=$(%s)
		if [ -z "$TARGET" ]; then
			echo "FILE_NOT_FOUND"
			exit 1
		fi
		SIZE=$(wc -c < "$TARGET" | awk '{print $1}')
		echo "SIZE:$SIZE"
		cat "$TARGET" | %s
	`, resolveCmd, fetchDataCmd)

	var stdoutBuf bytes.Buffer
	var stderrBuf bytes.Buffer
	session.Stdout = &stdoutBuf
	session.Stderr = &stderrBuf

	done := make(chan error, 1)
	go func() {
		done <- session.Run(fullCmd)
	}()

	select {
	case <-ctx.Done():
		session.Signal(ssh.SIGKILL)
		return nil, ctx.Err()
	case err := <-done:
		outputStr := stdoutBuf.String()
		if strings.Contains(outputStr, "FILE_NOT_FOUND") {
			return nil, fmt.Errorf("arquivo remoto não encontrado: %s", pattern)
		}
		if err != nil {
			return nil, fmt.Errorf("erro execução remota via ssh: %s | stderr: %s", err, stderrBuf.String())
		}
	}

	rawOut := stdoutBuf.String()
	lines := strings.Split(rawOut, "\n")
	
	var fileSizeBytes int64
	var actualLines []string
	
	for i, l := range lines {
		if i == 0 && strings.HasPrefix(l, "SIZE:") {
			fmt.Sscanf(l, "SIZE:%d", &fileSizeBytes)
			continue
		}
		if i == len(lines)-1 && l == "" {
			continue
		}
		actualLines = append(actualLines, l)
	}

	if len(actualLines) > opts.MaxLines {
		actualLines = actualLines[len(actualLines)-opts.MaxLines:]
	}

	return &LogContent{
		Lines:         actualLines,
		TotalLines:    len(actualLines),
		FileSizeBytes: fileSizeBytes,
		ReadLines:     len(actualLines),
	}, nil
}
