#pragma once
#include <stdint.h>
#include <stddef.h>
namespace fl {
constexpr unsigned MAX_FRAME=512,MAX_JPEG=262144;
enum Result { NONE=0,ARMED=1,ACCEPTED=2,WINDOW_EXPIRED=3,SECRET_EXPIRED=4,BLOCKED=5,NOT_ARMED=6,BAD_FRAME=7,BAD_CONFIG=8 };
struct Config {char ssid[33],password[64],origin[65],device[37],token[44];uint32_t ttl;};
void wipe(void*,size_t);
bool same(const char*,const char*);
bool uuid(const char*);
bool token(const char*);
bool origin(const char*);
uint32_t crc32(const uint8_t*,size_t);
bool jpeg(const uint8_t*,size_t);
uint64_t utcMillis(const char*);
bool challenge(const char*,const char*,const char*,uint32_t,uint64_t,uint64_t);
bool receipt(bool,const char*,const char*,const char*);
class State {
 public:
  State();
  void reset();
  Result begin(uint32_t,bool);
  Result feed(uint8_t,uint32_t);
  Result tick(uint32_t);
  bool ready() const;
  bool armed() const;
  const Config& config() const;
  bool empty() const;
 private:
  Config cfg;uint8_t raw[MAX_FRAME];uint32_t deadline,expiry;unsigned used,expected;bool active,window;
  Result parse(uint32_t);
};
}
