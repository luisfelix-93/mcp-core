package vectorstore

import (
	"context"
	"testing"
)

func TestFormatVector(t *testing.T) {
	tests := []struct {
		name     string
		input    []float32
		expected string
	}{
		{
			name:     "Vetor Vazio",
			input:    []float32{},
			expected: "[]",
		},
		{
			name:     "Vetor Simples",
			input:    []float32{0.1, 0.2, 0.3},
			expected: "[0.1,0.2,0.3]",
		},
		{
			name:     "Vetor com Negativos",
			input:    []float32{-1.5, 0.0, 3.1415},
			expected: "[-1.5,0,3.1415]",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := formatVector(tt.input)
			if result != tt.expected {
				t.Errorf("esperava %s, obteve %s", tt.expected, result)
			}
		})
	}
}

func TestParseVector(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected []float32
		err      bool
	}{
		{
			name:     "Sucesso Vetor Simples",
			input:    "[0.1,0.2,0.3]",
			expected: []float32{0.1, 0.2, 0.3},
			err:      false,
		},
		{
			name:     "Sucesso Vetor Vazio",
			input:    "[]",
			expected: []float32{},
			err:      false,
		},
		{
			name:     "Sucesso com Espaços",
			input:    "[ -1.5, 0 , 3.1415 ]",
			expected: []float32{-1.5, 0, 3.1415},
			err:      false,
		},
		{
			name:     "Formato Inválido sem Colchetes",
			input:    "0.1,0.2,0.3",
			expected: nil,
			err:      true,
		},
		{
			name:     "Formato Inválido Elemento Não Numérico",
			input:    "[0.1,abc,0.3]",
			expected: nil,
			err:      true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := parseVector(tt.input)
			if tt.err {
				if err == nil {
					t.Fatal("esperava erro, obteve nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("esperava sucesso, obteve erro: %v", err)
			}
			if len(result) != len(tt.expected) {
				t.Fatalf("tamanho incorreto. Esperava %d, obteve %d", len(tt.expected), len(result))
			}
			for i, v := range result {
				if v != tt.expected[i] {
					t.Errorf("valor na posicao %d incorreto. Esperava %f, obteve %f", i, tt.expected[i], v)
				}
			}
		})
	}
}

func TestStore_ValidationErrors(t *testing.T) {
	store := NewPostgresVectorStore(nil) // Passar db nil para testar erros de validação antes de bater no banco

	t.Run("SaveDocument Erro de Validação", func(t *testing.T) {
		err := store.SaveDocument(context.Background(), Document{
			TenantID: "", // vazio
			Content:  "teste",
		})
		if err == nil {
			t.Fatal("esperava erro de validacao para tenant_id vazio, obteve nil")
		}
	})

	t.Run("SearchSimilar Erro de Validação", func(t *testing.T) {
		_, err := store.SearchSimilar(context.Background(), "", []float32{0.1}, 3)
		if err == nil {
			t.Fatal("esperava erro de validacao para tenant_id vazio, obteve nil")
		}
	})
}
