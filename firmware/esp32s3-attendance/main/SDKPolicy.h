#pragma once
// Must consume the SDK's generated header, never sketch-level override defines.
#include <sdkconfig.h>
namespace fl {
constexpr bool sdkPolicy(bool none,bool flash,bool uart,bool enabled,bool silent,bool wifiNVS,unsigned logMax,bool gdb){
 return none&&!flash&&!uart&&!enabled&&silent&&!wifiNVS&&logMax==0&&!gdb;
}
inline bool generatedSDKSafe(){
 // Missing positive policy evidence fails closed. Unset Kconfig bools are absent.
#if !defined(CONFIG_ESP_COREDUMP_ENABLE_TO_NONE) || !CONFIG_ESP_COREDUMP_ENABLE_TO_NONE || !defined(CONFIG_ESP_SYSTEM_PANIC_SILENT_REBOOT) || !CONFIG_ESP_SYSTEM_PANIC_SILENT_REBOOT || !defined(CONFIG_LOG_MAXIMUM_LEVEL)
 return false;
#elif (defined(CONFIG_ESP_COREDUMP_ENABLE_TO_FLASH) && CONFIG_ESP_COREDUMP_ENABLE_TO_FLASH) || (defined(CONFIG_ESP_COREDUMP_ENABLE_TO_UART) && CONFIG_ESP_COREDUMP_ENABLE_TO_UART) || (defined(CONFIG_ESP_COREDUMP_ENABLE) && CONFIG_ESP_COREDUMP_ENABLE) || (defined(CONFIG_ESP_WIFI_NVS_ENABLED) && CONFIG_ESP_WIFI_NVS_ENABLED) || (defined(CONFIG_ESP_SYSTEM_GDBSTUB_RUNTIME) && CONFIG_ESP_SYSTEM_GDBSTUB_RUNTIME) || (defined(CONFIG_ESP_SYSTEM_PANIC_GDBSTUB) && CONFIG_ESP_SYSTEM_PANIC_GDBSTUB) || CONFIG_LOG_MAXIMUM_LEVEL != 0
 return false;
#else
 return true;
#endif
}
}
