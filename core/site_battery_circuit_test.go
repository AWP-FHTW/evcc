package core

import (
	"testing"
	"time"

	"github.com/evcc-io/evcc/api"
	"github.com/evcc-io/evcc/core/circuit"
	"github.com/evcc-io/evcc/util"
	"github.com/evcc-io/evcc/util/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

func TestBatteryCircuitOverloadRecovery(t *testing.T) {
	for _, tc := range []struct {
		name     string
		limit    float64
		external bool
	}{
		{name: "known limit", limit: 12000},
		{name: "unknown limit"},
		{name: "external unknown limit", external: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			power := 1200.0
			meter := api.NewMockMeter(ctrl)
			meter.EXPECT().CurrentPower().DoAndReturn(func() (float64, error) { return power, nil }).AnyTimes()
			c, err := circuit.New(util.NewLogger("circuit"), "grid", 0, 14000, meter, time.Minute)
			require.NoError(t, err)
			batCon := batteryControllerMock(ctrl)
			batCon.EXPECT().SetBatteryMode(gomock.Any()).Return(nil).AnyTimes()
			var bat api.Meter = &struct {
				api.Meter
				api.BatteryController
			}{BatteryController: batCon}
			if tc.limit > 0 {
				bat = &struct {
					api.Meter
					api.BatteryController
					api.BatteryPowerLimiter
				}{BatteryController: batCon, BatteryPowerLimiter: &mockBatteryPowerLimiter{charge: tc.limit}}
			}
			site := &Site{
				log:           util.NewLogger("site"),
				circuit:       c,
				batteryMeters: []config.Device[api.Meter]{config.NewStaticDevice(config.Named{}, bat)},
			}
			update := func(request bool) bool {
				t.Helper()
				require.NoError(t, c.Update(nil))
				if tc.external {
					site.batteryModeExternal = api.BatteryNormal
					if request {
						site.batteryModeExternal = api.BatteryCharge
					}
				}
				return site.updateBatteryMode(request, false, api.Rate{})
			}

			assert.True(t, update(true), "the first start defers the loadpoint")
			assert.Equal(t, api.BatteryCharge, site.GetBatteryMode())

			power = 23534
			assert.False(t, update(true))
			assert.Equal(t, api.BatteryHoldDischarge, site.GetBatteryMode())

			power = 1200
			for range 3 {
				update(true)
				expected := api.BatteryHoldDischarge
				if tc.limit > 0 {
					expected = api.BatteryCharge
				}
				assert.Equal(t, expected, site.GetBatteryMode())
			}

			update(false)
			assert.Equal(t, api.BatteryNormal, site.GetBatteryMode())
			assert.True(t, update(true), "a new charge request can retry")
			assert.Equal(t, api.BatteryCharge, site.GetBatteryMode())
		})
	}
}

func TestBatteryCircuitStartWithRunningLoad(t *testing.T) {
	ctrl := gomock.NewController(t)
	meter := api.NewMockMeter(ctrl)
	meter.EXPECT().CurrentPower().Return(12200.0, nil)
	c, err := circuit.New(util.NewLogger("circuit"), "grid", 0, 14000, meter, time.Minute)
	require.NoError(t, err)
	require.NoError(t, c.Update(nil))
	batCon := batteryControllerMock(ctrl)
	batCon.EXPECT().SetBatteryMode(api.BatteryHoldDischarge).Return(nil)
	bat := &struct {
		api.Meter
		api.BatteryController
		api.BatteryPowerLimiter
	}{BatteryController: batCon, BatteryPowerLimiter: &mockBatteryPowerLimiter{charge: 12000}}
	site := &Site{
		log:           util.NewLogger("site"),
		circuit:       c,
		batteryMeters: []config.Device[api.Meter]{config.NewStaticDevice(config.Named{}, api.Meter(bat))},
	}
	assert.False(t, site.updateBatteryMode(true, false, api.Rate{}))
	assert.Equal(t, api.BatteryHoldDischarge, site.GetBatteryMode())
}
