#import <Cocoa/Cocoa.h>
#import <objc/runtime.h>

static IMP orig_setActivationPolicy = NULL;

static BOOL hooked_setActivationPolicy(id self, SEL _cmd, NSApplicationActivationPolicy policy) {
    if (policy == NSApplicationActivationPolicyRegular) {
        policy = NSApplicationActivationPolicyAccessory;
    }
    return ((BOOL (*)(id, SEL, NSApplicationActivationPolicy))orig_setActivationPolicy)(self, _cmd, policy);
}

__attribute__((constructor))
static void init_uxplay_accessory(void) {
    Method m = class_getInstanceMethod([NSApplication class], @selector(setActivationPolicy:));
    if (m != NULL) {
        orig_setActivationPolicy = method_setImplementation(m, (IMP)hooked_setActivationPolicy);
    }
}
