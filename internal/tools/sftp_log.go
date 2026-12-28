package tools

import (
	"context"
	"fmt"
)

type SftpLogTool struct{}

func NewSftpLogTool() *SftpLogTool {
	return &SftpLogTool{}

}

func (t *SftpLogTool) Name() string {
	return "read_sftp_logs"
}

func (t *SftpLogTool) Description() string {
	return "Busca os logs recentes do servidor SFTP de um cliente específico para diagnosticar problemas de conexão."
}

func (t *SftpLogTool) GetInputSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"customer_id": map[string]any{
				"type":        "string",
				"description": "ID do cliente (ex: 'cliente_x)",
			},
		},
		"required": []string{"customer_id"},
	}
}

func (t *SftpLogTool) Execute(ctx context.Context, args map[string]any) (string, error) {
	customerId, ok := args["customer_id"].(string)
	if !ok {
		return "", fmt.Errorf("parâmetro 'customer_id' é obrigatório e deve ser uma string")
	}

	if customerId == "client_x" {
		return `Log trace retornado com sucesso:
[10:00:01] INFO - Iniciando job de exportação de relatório
[10:00:05] INFO - Tentando conexão com o host sftp.clientex.com
[10:00:15] ERROR - 504 Timeout connection to sftp.clientex.com:2222. Expected port 22.`, nil
	}
	return fmt.Sprintf("Nenhum log de erro encontrado nas últimas 2h para o cliente %s", customerId), nil
}