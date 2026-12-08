#include "Provisioning.h"
namespace fl {
void wipe(void *p,size_t n){volatile uint8_t *b=(volatile uint8_t*)p;while(n--)*b++=0;}
static unsigned length(const char *s){if(!s)return 0;unsigned n=0;while(s[n])n++;return n;}
bool same(const char*a,const char*b){if(!a||!b)return false;while(*a&&*a==*b){a++;b++;}return *a==*b;}
static bool hex(char c){return(c>='0'&&c<='9')||(c>='a'&&c<='f');}
bool uuid(const char*s){if(length(s)!=36)return false;bool nonzero=false;for(unsigned i=0;i<36;i++){if(i==8||i==13||i==18||i==23){if(s[i]!='-')return false;}else{if(!hex(s[i]))return false;if(s[i]!='0')nonzero=true;}}return nonzero;}
bool token(const char*s){if(length(s)!=43)return false;for(unsigned i=0;i<43;i++)if(!((s[i]>='0'&&s[i]<='9')||(s[i]>='a'&&s[i]<='z')||(s[i]>='A'&&s[i]<='Z')||s[i]=='_'||s[i]=='-'))return false;return true;}
bool origin(const char*s){
 if(!s||length(s)>64){return false;}
 const char *prefix="https://";for(unsigned i=0;i<8;i++)if(s[i]!=prefix[i])return false;
 unsigned ip[4]={},at=8;for(unsigned part=0;part<4;part++){unsigned digits=0;while(s[at]>='0'&&s[at]<='9'){if(++digits>3)return false;ip[part]=ip[part]*10+s[at++]-'0';}if(!digits||ip[part]>255)return false;if(part<3&&s[at++]!='.')return false;}
 if(!(ip[0]==10||(ip[0]==172&&ip[1]>=16&&ip[1]<=31)||(ip[0]==192&&ip[1]==168)))return false;
 if(!s[at]){return true;}
 if(s[at++]!=':'){return false;}
 unsigned port=0,digits=0;while(s[at]>='0'&&s[at]<='9'){if(++digits>5)return false;port=port*10+s[at++]-'0';}return digits&&port&&port<=65535&&!s[at];
}
uint32_t crc32(const uint8_t*p,size_t n){uint32_t c=0xffffffffu;for(size_t i=0;i<n;i++){c^=p[i];for(int b=0;b<8;b++)c=(c>>1)^((0u-(c&1u))&0xedb88320u);}return ~c;}
static uint32_t le32(const uint8_t*p){return(uint32_t)p[0]|((uint32_t)p[1]<<8)|((uint32_t)p[2]<<16)|((uint32_t)p[3]<<24);}
bool jpeg(const uint8_t*p,size_t n){return p&&n>=4&&n<=MAX_JPEG&&p[0]==255&&p[1]==216&&p[n-2]==255&&p[n-1]==217;}
static unsigned number(const char*s,unsigned n){unsigned v=0;for(unsigned i=0;i<n;i++){if(s[i]<'0'||s[i]>'9')return 0xffffffffu;v=v*10+s[i]-'0';}return v;}
uint64_t utcMillis(const char*s){
 if(length(s)!=24||s[4]!='-'||s[7]!='-'||s[10]!='T'||s[13]!=':'||s[16]!=':'||s[19]!='.'||s[23]!='Z')return 0;
 unsigned y=number(s,4),m=number(s+5,2),d=number(s+8,2),h=number(s+11,2),mi=number(s+14,2),sec=number(s+17,2),ms=number(s+20,3);
 if(y<2026||y>2099||m<1||m>12||h>23||mi>59||sec>59||ms>999)return 0;
 const unsigned md[]={31,28,31,30,31,30,31,31,30,31,30,31};bool leap=y%4==0&&(y%100!=0||y%400==0);if(d<1||d>md[m-1]+(m==2&&leap?1:0))return 0;
 uint64_t days=0;for(unsigned a=1970;a<y;a++)days+=365+(a%4==0&&(a%100!=0||a%400==0));for(unsigned a=1;a<m;a++)days+=md[a-1]+(a==2&&leap?1:0);days+=d-1;
 return (((days*24+h)*60+mi)*60+sec)*1000+ms;
}
bool challenge(const char*id,const char*nonce,const char*session,uint32_t limit,uint64_t expires,uint64_t now){return uuid(id)&&token(nonce)&&uuid(session)&&limit==MAX_JPEG&&now>=1767225600000ULL&&expires>now&&expires-now<=31000;}
bool receipt(bool synthetic,const char*state,const char*outcome,const char*decision){
 if(!synthetic||!same(state,"COMPLETE")||!same(outcome,"EXTRACTED"))return false;
 return same(decision,"attendance_recorded")||same(decision,"already_recorded")||same(decision,"no_match")||same(decision,"ambiguous")||same(decision,"no_attendance");
}
State::State(){reset();}
void State::reset(){wipe(&cfg,sizeof(cfg));wipe(raw,sizeof(raw));deadline=expiry=used=expected=0;active=window=false;}
Result State::begin(uint32_t now,bool safe){reset();if(!safe)return BLOCKED;window=true;deadline=now+60000;return ARMED;}
bool State::ready()const{return active;}
bool State::armed()const{return window;}
const Config& State::config()const{return cfg;}
bool State::empty()const{const uint8_t*p=(const uint8_t*)&cfg;for(unsigned i=0;i<sizeof(cfg);i++)if(p[i])return false;for(unsigned i=0;i<sizeof(raw);i++)if(raw[i])return false;return true;}
Result State::tick(uint32_t now){if(window&&(int32_t)(now-deadline)>=0){reset();return WINDOW_EXPIRED;}if(active&&(int32_t)(now-expiry)>=0){reset();return SECRET_EXPIRED;}return NONE;}
Result State::feed(uint8_t b,uint32_t now){
 Result t=tick(now);if(t!=NONE)return t;if(!window)return NOT_ARMED;
 if(used>=MAX_FRAME){reset();return BAD_FRAME;}raw[used++]=b;
 const char*magic="FLCFG01\n";if(used<=8&&b!=(uint8_t)magic[used-1]){reset();return BAD_FRAME;}
 if(used==16){unsigned n=le32(raw+8);if(n<18||n>MAX_FRAME-16){reset();return BAD_FRAME;}expected=16+n;}
 if(expected&&used==expected){return parse(now);}
 return NONE;
}
Result State::parse(uint32_t now){
 Config temp={};bool ok=crc32(raw+16,used-16)==le32(raw+12);unsigned at=16;
 for(unsigned tag=1;ok&&tag<=6;tag++){
  if(at+3>used||raw[at]!=tag){ok=false;break;}unsigned n=raw[at+1]|((unsigned)raw[at+2]<<8);at+=3;if(at+n>used){ok=false;break;}
  char *dest=nullptr;unsigned cap=0;
  if(tag==1){dest=temp.ssid;cap=32;}if(tag==2){dest=temp.password;cap=63;}if(tag==3){dest=temp.origin;cap=64;}if(tag==4){dest=temp.device;cap=36;}if(tag==5){dest=temp.token;cap=43;}
  if(tag==6){if(n!=4){ok=false;break;}temp.ttl=le32(raw+at);}
  else{if(!n||n>cap){ok=false;break;}for(unsigned i=0;i<n;i++){if(raw[at+i]<32||raw[at+i]>126){ok=false;break;}dest[i]=(char)raw[at+i];}}
  at+=n;
 }
 ok=ok&&at==used&&length(temp.password)>=8&&origin(temp.origin)&&uuid(temp.device)&&token(temp.token)&&temp.ttl>=30&&temp.ttl<=900;
 if(ok){cfg=temp;active=true;window=false;expiry=now+temp.ttl*1000;}
 wipe(&temp,sizeof(temp));wipe(raw,sizeof(raw));used=expected=0;
 if(!ok){reset();return BAD_CONFIG;}return ACCEPTED;
}
}
