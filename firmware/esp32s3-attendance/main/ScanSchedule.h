#pragma once
#include <stdint.h>

namespace fl {
struct ScanSchedule {
 enum State { DISARMED, STANDBY, SCANNING, BACKOFF };
 State state=DISARMED;
 uint32_t next=0;
 uint32_t retry=2500;

 void arm(uint32_t now){state=STANDBY;next=now;retry=2500;}
 void stop(){state=DISARMED;next=0;retry=2500;}
 bool due(uint32_t now)const{return state!=DISARMED&&int32_t(now-next)>=0;}
 void standby(uint32_t now){state=STANDBY;next=now+2500;retry=2500;}
 void scanning(uint32_t now,bool reliable=true){state=SCANNING;next=now+2500;if(reliable)retry=2500;}
 void failure(uint32_t now){
  state=BACKOFF;next=now+retry;retry=retry>=15000?30000:retry*2;
 }
};
}
