# Arquitetura do Sistema: MCP Core

O `mcp-core` é projetatado seguindo princípios de **Clean Architecture** e **SOLID**, permitindo que novas ferramentas e formas de transporte sejam adicionadas sem afetar o núcleo do sistema.

## 🏗️ Camadas do Sistema

### 1. Camada de Domínio (`internal/domain`)
- **Independência**: Não possui dependências de outras camadas.
- **Contratos**: Define as interfaces `Tool`, `Engine`, `Authenticator` e `LogReader`.
- **Contexto**: Gerencia valores de contexto como `TenantID` e `APIKey`.

### 2. Camada de Use Case (`internal/usecase`)
- **Engine**: O roteador central que gerencia o registro e execução de ferramentas.
- **Orquestração**: Não conhece detalhes de infraestrutura (como arquivos ou conexões SSH).

### 3. Camada de Ferramentas (`internal/tools`)
- **Implementações**: Cada ferramenta (Loki, LogAnalyzer) reside aqui.
- **Lógica de Negócio de Tool**: Valida esquemas de entrada e formata a saída para consumo por IAs.
- **Factory Pattern**: No `LogAnalyzerTool`, um factory interno decide qual driver de leitura (`Local` vs `SSH`) instanciar baseado no contexto do usuário.

### 4. Camada de Infraestrutura (`internal/infrastructure`)
- **Transporte**: SSE e Stdio handlers.
- **Comunicação**: Clientes gRPC para o `auth-api`.
- **Drivers de I/O**: Implementações reais de `LocalLogReader` e `SSHLogReader`.

## 🔄 Fluxo de Uma Requisição

1. **Chegada**: IA envia `tools/call`.
2. **Autorização**: O Engine intercepta, extrai o Token da sessão e chama `auth-api` via gRPC (`AuthorizeToolExecution`).
3. **Configuração**: O `auth-api` retorna os dados secretos do cliente (IP do servidor, Path do log, Chaves SSH).
4. **Resolução**: A ferramenta `LogAnalyzer` usa o config para escolher o driver SSH ou Local.
5. **Execução**:
   - O driver SSH executa comandos remotos (Head/Tail/Grep).
   - O driver Local lê via OS.
6. **Parsing**: O `LogParser` independente de fonte processa o texto bruto em um sumário estruturado.
7. **Retorno**: Resposta JSON-RPC enviada via Stdio ou SSE.

## 🛠️ Padrões de Design Utilizados

- **Factory Method**: Para criação de leitores de log em runtime.
- **Strategy Pattern**: Diferentes estratégias de leitura (Local/SSH) para a mesma interface.
- **Registry Pattern**: Central de registro de ferramentas no Engine.
- **Dependency Inversion**: Ferramentas dependem de interfaces (`LogReader`), não de implementações concretas.
