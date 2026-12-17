package postgres

import (
	"testing"
	"time"
)

func TestListenerRetryDelayAfterHealthyConnection(t *testing.T) {
	now := time.Now()
	for _, tc := range []struct {
		ready time.Time
		want  time.Duration
	}{
		{time.Time{}, channelListenerMaxBackoff},
		{now.Add(-time.Second), channelListenerMaxBackoff},
		{now.Add(-time.Hour), channelListenerInitialBackoff},
	} {
		if got := listenerRetryDelay(channelListenerMaxBackoff, tc.ready, now); got != tc.want {
			t.Fatalf("got %s want %s", got, tc.want)
		}
	}
}
