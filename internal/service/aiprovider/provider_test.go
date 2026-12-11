package aiprovider

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/wannanbigpig/gin-layout/config"
	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

func TestProviderEndpointAndCredentialValidation(t *testing.T) {
	fields := form.AIProviderFields{Name: "test", Protocol: ProtocolOpenAI, Model: "writer", APIKey: "sample"}
	for _, endpoint := range []string{"http://api.example/v1", "https:///v1", "https://user:pass@api.example", "https://api.example/v1?key=test", "https://api.example/v1#part"} {
		fields.BaseURL = endpoint
		require.Error(t, applyFields(&model.AIProvider{}, &fields))
	}
	fields.BaseURL = " https://api.example/v1/ "
	t.Cleanup(config.UpdateConfigForTesting(func(c *config.Conf) { c.Security.CredentialEncryptionKey = "" }))
	var businessErr *e.BusinessError
	require.ErrorAs(t, applyFields(&model.AIProvider{}, &fields), &businessErr)
	require.Equal(t, e.ServiceDependencyNotReady, businessErr.GetCode())
	fields.APIKey = ""
	require.Error(t, applyFields(&model.AIProvider{}, &fields))
	existing := model.AIProvider{BaseURL: "https://API.EXAMPLE:443/v2", APIKeyCiphertext: "existing-ciphertext"}
	require.NoError(t, applyFields(&existing, &fields))
	require.Equal(t, "existing-ciphertext", existing.APIKeyCiphertext)
	require.Equal(t, "https://api.example/v1", existing.BaseURL)
	for _, changed := range []string{"https://another.example/v1", "https://api.example:8443/v1"} {
		fields.BaseURL = changed
		require.Error(t, applyFields(&existing, &fields))
	}
}
