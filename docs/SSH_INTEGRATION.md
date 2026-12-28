# Integração SSH Remota

O `mcp-core` estende a capacidade de análise de logs para além do servidor local, utilizando o protocolo SSH para acessar ambientes remotos (Nuvens, On-premise, etc.) de forma segura e performática.

## 🚀 Filosofia de Performance

Diferente de soluções que baixam o arquivo de log via SFTP/SCP, o `mcp-core` utiliza a abordagem **"Compute on the Edge"**:
- Executamos comandosUnix nativos (`tail`, `grep`, `wc`) via SSH Session.
- Apenas a "janela" relevante do log (ex: últimas 1000 linhas) trafega pela rede.
- Isso permite analisar arquivos de Gigabytes em segundos, sem consumir RAM do servidor MCP.

## 🔒 Segurança em Primeiro Lugar

### Proteção Contra Shell Injection (RCE)
Implementamos múltiplas camadas de sanitização no `LogAnalyzerTool`:
- **Path Validation**: Apenas caminhos absolutos seguros, sem `..` e com extensões permitidas (`.txt`, `.log`).
- **Filter Sanitization**: O campo `filter_level` é validado via Regex para aceitar apenas caracteres alfanuméricos, impedindo o encadeamento de comandos (ex: `; rm -rf /`).
- **Shell Quoting**: Todos os inputs são encapsulados em aspas simples no sub-shell remoto.

### Gerenciamento de Chaves
- As chaves privadas RSA/PEM não são armazenadas no disco do `mcp-core`.
- Elas são obtidas dinamicamente do `auth-api` (banco de dados criptografado) e mantidas apenas em memória durante o ciclo de vida da execução da ferramenta.

## ⚙️ Funcionamento do Driver

1. **Conexão**: Usa `golang.org/x/crypto/ssh` para estabelecer conexão TCP.
2. **Wildcard Resolution**: Se o caminho conter `*`, o driver executa `ls -1t [path] | head -n 1` para encontrar o arquivo de log mais recente.
3. **Extraction**:
   - `tail -n [lines]` (Modo padrão).
   - `grep -i [filter]` (Se filtro estiver presente).
4. **Metadata**: O tamanho do arquivo é capturado via `wc -c` para compor o sumário final.

## 📋 Requisitos do Servidor Remoto

- Servidor Linux com SSH habilitado.
- Usuário com permissão de leitura no arquivo de log.
- Comandos `ls`, `tail`, `grep` e `cat` disponíveis no PATH.
