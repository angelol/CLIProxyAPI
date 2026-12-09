//go:build darwin && cgo

package refreshguard

/*
#cgo LDFLAGS: -framework IOKit -framework CoreFoundation -framework SystemConfiguration
#include <IOKit/IOKitLib.h>
#include <IOKit/pwr_mgt/IOPM.h>
#include <IOKit/pwr_mgt/IOPMLib.h>
#include <SystemConfiguration/SystemConfiguration.h>

typedef struct { int ok; int awake; int network; char epoch[128]; } refresh_power;
static refresh_power refresh_power_state(void) {
    refresh_power state = {0};
    io_registry_entry_t root = IORegistryEntryFromPath(kIOMainPortDefault, "IOPower:/IOPowerConnection/IOPMrootDomain");
    if (!root) root = IOServiceGetMatchingService(kIOMainPortDefault, IOServiceMatching("IOPMrootDomain"));
    if (!root) return state;
    CFTypeRef caps = IORegistryEntryCreateCFProperty(root, CFSTR("System Capabilities"), kCFAllocatorDefault, 0);
    CFTypeRef epoch = IORegistryEntryCreateCFProperty(root, CFSTR("SleepWakeUUID"), kCFAllocatorDefault, 0);
    int value = 0;
    if (caps && CFGetTypeID(caps) == CFNumberGetTypeID() && CFNumberGetValue(caps, kCFNumberIntType, &value)) {
        state.ok = 1;
        state.awake = (value & (kIOPMSystemCapabilityCPU | kIOPMSystemCapabilityGraphics)) == (kIOPMSystemCapabilityCPU | kIOPMSystemCapabilityGraphics);
    }
    if (epoch && CFGetTypeID(epoch) == CFStringGetTypeID()) CFStringGetCString(epoch, state.epoch, sizeof(state.epoch), kCFStringEncodingUTF8);
    if (caps) CFRelease(caps);
    if (epoch) CFRelease(epoch);
    IOObjectRelease(root);
    SCNetworkReachabilityRef reach = SCNetworkReachabilityCreateWithName(NULL, "platform.claude.com");
    SCNetworkReachabilityFlags flags = 0;
    if (reach) {
        state.network = SCNetworkReachabilityGetFlags(reach, &flags) && (flags & kSCNetworkReachabilityFlagsReachable) && !(flags & kSCNetworkReachabilityFlagsConnectionRequired);
        CFRelease(reach);
    }
    return state;
}
static IOReturn refresh_hold(IOPMAssertionID *assertion) {
    return IOPMAssertionCreateWithDescription(kIOPMAssertPreventUserIdleSystemSleep,
        CFSTR("CLIProxyAPI OAuth token refresh"), CFSTR("Save rotated credentials before idle sleep"),
        NULL, NULL, 120, kIOPMAssertionTimeoutActionTurnOff, assertion);
}
*/
import "C"

import (
	"context"
	"fmt"
	"sync"
	"time"
)

var macProtector = protector{state: readPowerState, acquire: holdIdleSleep, now: time.Now}

func readPowerState() (powerState, error) {
	s := C.refresh_power_state()
	if s.ok == 0 {
		return powerState{}, fmt.Errorf("IOKit power state unavailable")
	}
	return powerState{awake: s.awake != 0, networkReady: s.network != 0, epoch: C.GoString(&s.epoch[0])}, nil
}

func holdIdleSleep() (func(), error) {
	var id C.IOPMAssertionID
	if code := C.refresh_hold(&id); code != 0 {
		return nil, fmt.Errorf("IOKit assertion failed: %d", code)
	}
	var once sync.Once
	return func() { once.Do(func() { C.IOPMAssertionRelease(id) }) }, nil
}

// Begin refuses maintenance wakes and holds a bounded idle-sleep assertion until
// the caller has exchanged and durably saved its credentials. It never wakes the display.
func Begin(ctx context.Context) (func(), error) { return macProtector.begin(ctx) }
