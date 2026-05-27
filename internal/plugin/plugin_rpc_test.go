package plugin

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	rpcplugin "github.com/argoproj/argo-rollouts/metricproviders/plugin/rpc"
	"github.com/argoproj/argo-rollouts/pkg/apis/rollouts/v1alpha1"
	goPlugin "github.com/hashicorp/go-plugin"
	log "github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var testHandshake = goPlugin.HandshakeConfig{
	ProtocolVersion:  1,
	MagicCookieKey:   "ARGO_ROLLOUTS_RPC_PLUGIN",
	MagicCookieValue: "metricprovider",
}

// TestPluginViaRPC exercises the InitPlugin + Run code path through go-plugin's
// in-process reattach harness, verifying gob serialization works end-to-end.
func TestPluginViaRPC(t *testing.T) {
	impl := &RpcPlugin{
		LogCtx: *log.WithFields(log.Fields{"plugin-test": "gcp-metrics"}),
		api:    &mockAPI{promResponse: [][]float64{{0.1, 0.2}}},
	}
	pluginMap := map[string]goPlugin.Plugin{
		"RpcMetricProviderPlugin": &rpcplugin.RpcMetricProviderPlugin{Impl: impl},
	}

	ch := make(chan *goPlugin.ReattachConfig, 1)
	closeCh := make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go goPlugin.Serve(&goPlugin.ServeConfig{
		HandshakeConfig: testHandshake,
		Plugins:         pluginMap,
		Test: &goPlugin.ServeTestConfig{
			Context:          ctx,
			ReattachConfigCh: ch,
			CloseCh:          closeCh,
		},
	})

	var rc *goPlugin.ReattachConfig
	select {
	case rc = <-ch:
	case <-time.After(5 * time.Second):
		t.Fatal("plugin server did not produce a reattach config")
	}

	client := goPlugin.NewClient(&goPlugin.ClientConfig{
		HandshakeConfig: testHandshake,
		Plugins:         pluginMap,
		Reattach:        rc,
	})
	defer client.Kill()

	rpcClient, err := client.Client()
	require.NoError(t, err)
	raw, err := rpcClient.Dispense("RpcMetricProviderPlugin")
	require.NoError(t, err)
	p, ok := raw.(rpcplugin.MetricProviderPlugin)
	require.True(t, ok)

	initErr := p.InitPlugin()
	require.Empty(t, initErr.ErrorString, "InitPlugin returned: %s", initErr.ErrorString)

	cfgJSON, err := json.Marshal(Config{Project: "p", Query: "up", Interval: "10m"})
	require.NoError(t, err)
	metric := v1alpha1.Metric{
		SuccessCondition: "result[0][0] == 0.1",
		Provider: v1alpha1.MetricProvider{
			Plugin: map[string]json.RawMessage{
				ProviderName: cfgJSON,
			},
		},
	}
	measurement := p.Run(&v1alpha1.AnalysisRun{}, metric)
	assert.Equal(t, v1alpha1.AnalysisPhaseSuccessful, measurement.Phase)
	assert.Equal(t, "[[0.1,0.2]]", measurement.Value)
}
