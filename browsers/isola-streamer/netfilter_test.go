package main

import "testing"

func TestIsNetEventTypeOnlyHandledEvents(t *testing.T) {
	for _, m := range []string{
		"Network.requestWillBeSent", "Network.responseReceived",
		"Network.responseReceivedExtraInfo", "Network.loadingFinished", "Network.loadingFailed",
	} {
		if !isNetEventType(m) {
			t.Errorf("%s must reach the network monitor", m)
		}
	}
	for _, m := range []string{
		"Network.dataReceived", "Network.requestServedFromCache",
		"Network.resourceChangedPriority", "Network.webSocketFrameReceived", "Page.frameNavigated",
	} {
		if isNetEventType(m) || isCaptureEventType(m) {
			t.Errorf("%s is not handled and must be dropped before parsing", m)
		}
	}
}
