// Synthetic/non-human staging only. No credentials in source/image; no camera/network at boot.
#include <Arduino.h>
#include <WiFi.h>
#include <esp_wifi.h>
#include <esp_heap_caps.h>
#include <NetworkClientSecure.h>
#include <HTTPClient.h>
#include <esp_camera.h>
#include <cJSON.h>
#include <sys/time.h>
#include <nvs_flash.h>
#include <esp_netif.h>
#include <esp_system.h>
#include <freertos/queue.h>
#include <atomic>
#include <mbedtls/sha256.h>
#include "Provisioning.h"
#include "PublicCA.h"
#include "ReplyForward.h"
#include "SDKPolicy.h"
#include "ScanSchedule.h"

fl::State provision;
bool storageSafe=false;
char command[256]={};unsigned commandUsed=0;bool commandOverflow=false;
uint32_t nextCapture=0;
fl::ScanSchedule scan;
struct PilotScope { char id[37]={},notice[65]={},mode[32]={}; uint64_t expires=0; bool enabled=false;
 void reset(){fl::wipe(this,sizeof(*this));}
 bool active(uint64_t now){if(enabled&&now>=expires)reset();return enabled;}
 bool matches(const char*i,const char*n,const char*m,uint64_t now){return active(now)&&fl::same(id,i)&&fl::same(notice,n)&&fl::same(mode,m);}
} pilot;
uint64_t nowUTC();
void closeTransport();


bool sdkStorageSafe(){
 return fl::generatedSDKSafe();
}
void disconnectRAM(){
 closeTransport();
 if(WiFi.getMode()!=WIFI_OFF){
  WiFi.disconnect(false,false); // never erase AP/NVS
  if(esp_wifi_set_storage(WIFI_STORAGE_RAM)==ESP_OK){wifi_config_t blank={};esp_wifi_set_config(WIFI_IF_STA,&blank);fl::wipe(&blank,sizeof(blank));}
  WiFi.mode(WIFI_OFF);
 }
}
void clearSession(){scan.stop();disconnectRAM();provision.reset();pilot.reset();}
bool stillReady(){
 fl::Result event=provision.tick(millis());
 if(event==fl::SECRET_EXPIRED||event==fl::WINDOW_EXPIRED){scan.stop();disconnectRAM();pilot.reset();}
 return storageSafe&&provision.ready();
}
uint64_t nowUTC(){timeval v={};gettimeofday(&v,nullptr);return(uint64_t)v.tv_sec*1000+v.tv_usec/1000;}
namespace {
struct WifiSample {
 uint32_t tick;
 uint16_t event;
 int16_t value;
 int16_t extra;
};
StaticQueue_t wifiQueueState;
alignas(WifiSample) uint8_t wifiQueueStorage[16 * sizeof(WifiSample)];
QueueHandle_t wifiEvents = nullptr;
std::atomic<uint32_t> droppedWifiEvents{0};
std::atomic<uint32_t> wifiLinkGeneration{0};

// The Arduino network event task only queues numeric fields. Serial writes stay on loop.
void logWifiEvent(arduino_event_id_t event, arduino_event_info_t info){
 WifiSample row{millis(), static_cast<uint16_t>(event), -1, -1};
 switch(event){
 case ARDUINO_EVENT_WIFI_STA_CONNECTED:
  row.value=static_cast<int16_t>(info.wifi_sta_connected.authmode);
  row.extra=info.wifi_sta_connected.channel;
  break;
 case ARDUINO_EVENT_WIFI_STA_DISCONNECTED:
  wifiLinkGeneration.fetch_add(1, std::memory_order_relaxed);
  row.value=info.wifi_sta_disconnected.reason;
  break;
 case ARDUINO_EVENT_WIFI_STA_AUTHMODE_CHANGE:
  row.value=static_cast<int16_t>(info.wifi_sta_authmode_change.old_mode);
  row.extra=static_cast<int16_t>(info.wifi_sta_authmode_change.new_mode);
  break;
 case ARDUINO_EVENT_WIFI_STA_START:
 case ARDUINO_EVENT_WIFI_STA_STOP:
 case ARDUINO_EVENT_WIFI_STA_GOT_IP:
 case ARDUINO_EVENT_WIFI_STA_LOST_IP:
  wifiLinkGeneration.fetch_add(1, std::memory_order_relaxed);
  break;
 default:return;
 }
 if(xQueueSend(wifiEvents,&row,0)!=pdPASS)droppedWifiEvents.fetch_add(1,std::memory_order_relaxed);
}
void drainWifiEvents(){
 if(!wifiEvents)return;
 WifiSample row{};
 for(unsigned i=0;i<16&&xQueueReceive(wifiEvents,&row,0)==pdPASS;i++){
  Serial.printf("WIFI_DIAG event=%u tick_ms=%lu value=%d extra=%d\n",static_cast<unsigned>(row.event),
   static_cast<unsigned long>(row.tick),static_cast<int>(row.value),static_cast<int>(row.extra));
 }
 const auto dropped=droppedWifiEvents.exchange(0,std::memory_order_relaxed);
 if(dropped)Serial.printf("WIFI_DIAG_DROPPED count=%lu\n",static_cast<unsigned long>(dropped));
}
void logDhcpState(int &previous){
 auto *netif=esp_netif_get_handle_from_ifkey("WIFI_STA_DEF");
 esp_netif_dhcp_status_t state{};
 if(!netif||esp_netif_dhcpc_get_status(netif,&state)!=ESP_OK)return;
 if(previous==static_cast<int>(state))return;
 previous=static_cast<int>(state);
 Serial.printf("DHCP_DIAG state=%d tick_ms=%lu\n",previous,static_cast<unsigned long>(millis()));
}
}

bool networkReady(){
 if(!stillReady())return false;
 if(nowUTC()<1767225600000ULL){Serial.println("ERR UTC_REQUIRED");return false;}
 if(WiFi.status()!=WL_CONNECTED){
  closeTransport();
  // Core default is persistent. Set RAM mode BEFORE applying any new credentials.
  WiFi.persistent(false);
  if(!WiFi.mode(WIFI_STA)||esp_wifi_set_storage(WIFI_STORAGE_RAM)!=ESP_OK){clearSession();Serial.println("ERR WIFI_RAM_STORAGE");return false;}
  WiFi.setSleep(true);WiFi.setAutoReconnect(false);
  const fl::Config &c=provision.config();
  const int beginStatus=WiFi.begin(c.ssid,c.password);
  uint32_t start=millis();
  Serial.printf("WIFI_JOIN begin_status=%d tick_ms=%lu\n",beginStatus,static_cast<unsigned long>(start));
  int dhcpState=-1;
  while(WiFi.status()!=WL_CONNECTED&&millis()-start<10000){
   if(!stillReady())return false;
   logDhcpState(dhcpState);
   drainWifiEvents();
   delay(50);
  }
  logDhcpState(dhcpState);
  drainWifiEvents();
  const int linkStatus=WiFi.status();
  Serial.printf("WIFI_JOIN status=%d elapsed_ms=%lu rssi=%d\n",linkStatus,
   static_cast<unsigned long>(millis()-start),linkStatus==WL_CONNECTED?WiFi.RSSI():-127);
 }
 if(WiFi.status()!=WL_CONNECTED){
  closeTransport();Serial.println("ERR NETWORK_UNAVAILABLE");return false;}
 return stillReady();
}
void transportHeap(const char* stage) {
 const uint32_t internal=MALLOC_CAP_INTERNAL|MALLOC_CAP_8BIT;
 const uint32_t external=MALLOC_CAP_SPIRAM|MALLOC_CAP_8BIT;
 Serial.printf("TRANSPORT_HEAP stage=%s internal_free=%u internal_largest=%u internal_min=%u psram_free=%u psram_largest=%u\n",
  stage,(unsigned)heap_caps_get_free_size(internal),(unsigned)heap_caps_get_largest_free_block(internal),
  (unsigned)heap_caps_get_minimum_free_size(internal),(unsigned)heap_caps_get_free_size(external),
  (unsigned)heap_caps_get_largest_free_block(external));
}
void transportRequestID(const String& id) {
 if(!id.length()||id.length()>80)return;
 for(size_t i=0;i<id.length();++i){
  const char c=id[i];
  if(!((c>='a'&&c<='z')||(c>='A'&&c<='Z')||(c>='0'&&c<='9')||c=='-'||c=='_'||c=='/'||c=='.'))return;
 }
 Serial.printf("TRANSPORT_REQUEST_ID id=%s\n",id.c_str());
}
class Reply:public Stream{
 public:
  char bytes[4097]={};size_t used=0;uint32_t start=0;bool failed=false;
  void reset(){fl::wipe(bytes,sizeof(bytes));used=0;failed=false;start=millis();}
  size_t write(uint8_t b)override{return write(&b,1);}
  size_t write(const uint8_t*p,size_t n)override{if(n>4096-used||millis()-start>45000){failed=true;return 0;}memcpy(bytes+used,p,n);used+=n;bytes[used]=0;return n;}
  int available()override{return 0;}int read()override{return -1;}int peek()override{return -1;}void flush()override{}
};
class StagedTLS:public NetworkClientSecure{
 unsigned long uploadWriteIdleMs = 0;

public:

 void setUploadWriteBudget(bool enabled) {
  uploadWriteIdleMs = enabled ? 10000 : 0;
 }

 size_t write(const uint8_t* bytes, size_t length) override {
  if (!uploadWriteIdleMs) return NetworkClientSecure::write(bytes, length);
  // Arduino initializes this watchdog from TCP connect; HTTPClient's
  // setTimeout changes Stream/socket options but not this no-progress timer.
  const auto previous = sslclient->socket_timeout;
  sslclient->socket_timeout = uploadWriteIdleMs;
  const size_t written = NetworkClientSecure::write(bytes, length);
  sslclient->socket_timeout = previous;
  return written;
 }
 int connectStage()const{return sslclient->fl_connect_stage;}
 int socketError()const{return sslclient->fl_socket_error;}
 void reportSocketTiming(const char *phase) const {
  const auto &io=sslclient->fl_probe.application;
  Serial.printf("SOCKET_DIAG phase=%s send_start_ms=%lu send_end_ms=%lu send_ret=%d "
   "recv_start_ms=%lu recv_end_ms=%lu recv_ret=%d\n",phase,io.send_start_ms,io.send_end_ms,
   io.send_result,io.recv_start_ms,io.recv_end_ms,io.recv_result);
 }
};
class ScrubHTTP:public HTTPClient{
 public:
  void scrubEnd(){if(_headers.length())fl::wipe((void*)_headers.c_str(),_headers.length());end();}
  bool fixedLength() const { return _size >= 0 && _transferEncoding == HTTPC_TE_IDENTITY; }
  ~ScrubHTTP(){scrubEnd();}
};
namespace {
struct HTTPSConnection {
 StagedTLS tls;
 ScrubHTTP http;
 String origin;
 uint32_t networkGeneration = 0;
 bool inFlight = false;

 HTTPSConnection() {
  tls.setCACert(FINAL01_PUBLIC_CA);
  tls.setHandshakeTimeout(5);
  http.setConnectTimeout(5000);
  http.setFollowRedirects(HTTPC_DISABLE_FOLLOW_REDIRECTS);
 }

 void close() {
  http.setReuse(false);
  http.scrubEnd();
  tls.stop();
  origin = "";
 }
};

HTTPSConnection& transport() {
 static HTTPSConnection connection;
 return connection;
}
}

void closeTransport() { transport().close(); }

struct ChunkMetadata { size_t offset, total; const char* digest; };
int request(const String &path,const uint8_t*jpeg,size_t length,const char*nonce,const char*capture,
 Reply &reply,bool readOnly=false,bool scanRead=false,bool probe=false,const ChunkMetadata* part=nullptr,bool finish=false){
 reply.reset();
 const char* phase=probe?(jpeg?"probe_post":"probe_get"):scanRead?"scan_status":readOnly?"receipt":part?"part":(jpeg||finish)?"upload":"challenge";
 if(!stillReady()){Serial.printf("TRANSPORT_GUARD phase=%s reason=inactive\n",phase);return -1;}
 transportHeap(phase);
 const uint32_t started=millis();
 auto &connection = transport();
 if (connection.inFlight) return -1;
 connection.inFlight = true;
 struct RequestGuard {
  bool &inFlight;
  ~RequestGuard() { inFlight = false; }
 } guard{connection.inFlight};
 if (WiFi.status() != WL_CONNECTED) {
  connection.close();
  return -1;
 }
 const String origin(provision.config().origin);
 const auto generation = wifiLinkGeneration.load(std::memory_order_relaxed);
 if (origin != connection.origin || generation != connection.networkGeneration) connection.close();
 connection.origin = origin;
 connection.networkGeneration = generation;
 auto &tls = connection.tls;
 auto &http = connection.http;
 http.setReuse(true);
 http.setTimeout(finish ? 19000 : (jpeg ? 16000 : 8000));
 if (!http.begin(tls, origin + path)) {
  connection.close();
  Serial.printf("TRANSPORT_GUARD phase=%s reason=http_begin\n", phase);
  return -1;
 }
 char authorization[51]={};memcpy(authorization,"Device ",7);memcpy(authorization+7,provision.config().token,43);
 http.addHeader("Authorization",authorization);fl::wipe(authorization,sizeof(authorization));
 if (jpeg) {
  http.addHeader("Content-Type", (probe || part) ? "application/octet-stream" : "image/jpeg");
  if (!probe) {
   http.addHeader("Idempotency-Key", capture);
   http.addHeader("X-Capture-Nonce", nonce);
  }
 }
 if (part) {
  http.addHeader("X-Chunk-Offset", String(part->offset));
  http.addHeader("X-Frame-Bytes", String(part->total));
  http.addHeader("X-Frame-SHA256", part->digest);
 }
 if (finish) {
  http.addHeader("Idempotency-Key", capture);
  http.addHeader("X-Capture-Nonce", nonce);
 }
 const bool scoped=pilot.active(nowUTC());
 const char* headers[]={"X-FaceLink-Pilot","X-FaceLink-Notice","X-FaceLink-Data-Class","X-Request-ID"};
 http.collectHeaders(headers,4);
 if(scoped)http.addHeader("X-FaceLink-Pilot",pilot.id);
 const uint32_t httpStarted=millis();
 tls.setUploadWriteBudget(jpeg && !probe);
 int code=(readOnly||scanRead)?http.GET():part?http.PUT(const_cast<uint8_t*>(jpeg),length):http.POST(const_cast<uint8_t*>(jpeg),length);
 tls.setUploadWriteBudget(false);
 Serial.printf("HTTP_DIAG phase=%s roundtrip_ms=%lu wifi_status=%d rssi=%d\n",phase,
  static_cast<unsigned long>(millis()-httpStarted),static_cast<int>(WiFi.status()),
  WiFi.status()==WL_CONNECTED?WiFi.RSSI():-127);
 char tlsErrorText[128]={};
 const int tlsCode=tls.lastError(tlsErrorText,sizeof(tlsErrorText));
 Serial.printf("TRANSPORT_CONNECT phase=%s stage=%d socket_error=%d\n",phase,tls.connectStage(),tls.socketError());
 fl::wipe(tlsErrorText,sizeof(tlsErrorText));
 Serial.printf("TRANSPORT_RESULT phase=%s httpclient_raw=%d tls_raw=%d jpeg_bytes=%u elapsed_ms=%lu wifi_status=%d\n",
  phase,code,tlsCode,(unsigned)length,(unsigned long)(millis()-started),(int)WiFi.status());
 bool reusable = false;
 if(code>0){
  transportRequestID(http.header("X-Request-ID"));
  const int declared=http.getSize();
  const uint32_t readStarted=millis();
  const bool framed = http.fixedLength();
  if (!framed) http.setReuse(false);
  const int read = declared > 4096 ? -1 : http.writeToStream(&reply);
  reusable = framed && read == declared && !reply.failed;
  Serial.printf("HTTP_BODY_DIAG phase=%s read_ms=%lu\n",phase,static_cast<unsigned long>(millis()-readStarted));
  Serial.printf("TRANSPORT_RESPONSE phase=%s body_declared=%d body_read=%d overflow=%u\n",
   phase,declared,read,(unsigned)reply.failed);
  if(declared>4096||read<0||reply.failed)code=-1;
 }
 if(scoped&&code>=200&&code<300&&!pilot.matches(http.header(headers[0]).c_str(),http.header(headers[1]).c_str(),http.header(headers[2]).c_str(),nowUTC())){code=-2;pilot.reset();}
 tls.reportSocketTiming(phase);
 if (!reusable || code <= 0 || generation != wifiLinkGeneration.load(std::memory_order_relaxed)) {
  connection.close();
 } else {
  // end() wipes request headers and keeps only the connection HTTPClient permits.
  http.scrubEnd();
 }
 if(code==401||code==403){clearSession();Serial.println("ERR DEVICE_AUTH_REQUIRES_OPERATOR");}
 if(!stillReady())return -1;
 return code;
}
cJSON* unique(cJSON*obj,const char*key){cJSON*found=nullptr;for(cJSON*p=obj?obj->child:nullptr;p;p=p->next)if(p->string&&!strcmp(p->string,key)){if(found)return nullptr;found=p;}return found;}
const char* text(cJSON*obj,const char*key){cJSON*p=unique(obj,key);return cJSON_IsString(p)?p->valuestring:nullptr;}
void deleteJSON(cJSON*obj){
 for(cJSON*p=obj;p;p=p->next){if(p->child)deleteJSON(p->child);if(p->valuestring)fl::wipe(p->valuestring,strlen(p->valuestring));}
 // Caller deletes tree once; this function wipes values only.
}
cJSON* parseJSON(Reply&reply){
 unsigned depth=0;bool quoted=false,escape=false;
 if(strstr(reply.bytes,"\\u0000"))return nullptr;
 for(size_t i=0;i<reply.used;i++){char c=reply.bytes[i];if(quoted){if(escape)escape=false;else if(c=='\\')escape=true;else if(c=='"')quoted=false;}else if(c=='"')quoted=true;else if(c=='{'||c=='['){if(++depth>8)return nullptr;}else if(c=='}'||c==']'){if(!depth)return nullptr;depth--;}}
 if(depth||quoted)return nullptr;
 return cJSON_ParseWithLengthOpts(reply.bytes,reply.used+1,nullptr,true);
}
bool cameraStart(unsigned warmupMs=500){
 if(!psramFound()||ESP.getPsramSize()<8*1024*1024){Serial.println("ERR PSRAM_NOT_READY");return false;}
 camera_config_t c={};c.ledc_channel=LEDC_CHANNEL_0;c.ledc_timer=LEDC_TIMER_0;
 c.pin_d0=11;c.pin_d1=9;c.pin_d2=8;c.pin_d3=10;c.pin_d4=12;c.pin_d5=18;c.pin_d6=17;c.pin_d7=16;
 c.pin_xclk=15;c.pin_pclk=13;c.pin_vsync=6;c.pin_href=7;c.pin_sccb_sda=4;c.pin_sccb_scl=5;c.pin_pwdn=-1;c.pin_reset=-1;
 c.xclk_freq_hz=20000000;c.pixel_format=PIXFORMAT_JPEG;c.frame_size=FRAMESIZE_VGA;c.jpeg_quality=15;c.fb_count=1;c.fb_location=CAMERA_FB_IN_PSRAM;c.grab_mode=CAMERA_GRAB_WHEN_EMPTY;
 if(esp_camera_init(&c)!=ESP_OK){Serial.println("ERR CAMERA_INIT");return false;}
 sensor_t*s=esp_camera_sensor_get();if(!s||s->id.PID!=OV5640_PID){esp_camera_deinit();Serial.println("ERR OV5640_REQUIRED");return false;}delay(warmupMs);return true;
}
bool discardStartupFrames() {
 for (unsigned index = 0; index < 3; ++index) {
  camera_fb_t* frame = esp_camera_fb_get();
  if (!frame) return false;
  if (frame->buf && frame->len) fl::wipe(frame->buf, frame->len);
  esp_camera_fb_return(frame);
 }
 return true;
}

void showReceipt(Reply&reply,int code){
 if(code!=200){Serial.printf("ERR RECEIPT_HTTP status=%d\n",code>0?code:0);return;}
 cJSON*root=parseJSON(reply),*data=unique(root,"data");
 const char*state=text(data,"state"),*outcome=text(data,"outcome"),*decision=text(data,"decision");
 const bool scoped=pilot.active(nowUTC());
 bool valid=(!scoped?cJSON_IsTrue(unique(data,"synthetic_only")):cJSON_IsFalse(unique(data,"synthetic_only")))&&fl::receipt(true,state,outcome,decision);
 if(valid)Serial.printf("%s_DECISION=%s\n",pilot.enabled?"SCOPED_PILOT":"SYNTHETIC",decision);else Serial.println("ERR RESULT_UNCERTAIN");
 deleteJSON(root);cJSON_Delete(root);
}
bool scanScope();

constexpr bool needsReceiptRecovery(int status) {
 return status < 0 || status == 408 || (status >= 500 && status < 600);
}
static_assert(needsReceiptRecovery(-3) && needsReceiptRecovery(-1) && needsReceiptRecovery(503));
static_assert(!needsReceiptRecovery(200) && !needsReceiptRecovery(400) &&
              !needsReceiptRecovery(409) && !needsReceiptRecovery(422));
int sendCaptureParts(const String& path, const uint8_t* bytes, size_t length,
                     const char* nonce, const char* id, uint64_t deadline, Reply& reply) {
 constexpr size_t partSize = 1536;
 constexpr size_t totalLimit = 32 * 1024;
 if (!length || length > totalLimit) return -1;
 uint8_t digest[32]{};
 if (mbedtls_sha256(bytes, length, digest, 0) != 0) { fl::wipe(digest,sizeof(digest)); return -1; }
 char hex[65]{};
 constexpr char digits[] = "0123456789abcdef";
 for (size_t i = 0; i < sizeof(digest); ++i) {
  hex[i*2] = digits[digest[i] >> 4];
  hex[i*2+1] = digits[digest[i] & 15];
 }
 fl::wipe(digest,sizeof(digest));
 struct ClearHex { char* value; ~ClearHex() { fl::wipe(value,65); } } clearHex{hex};
 const String partPath = path + "/part";
 for (size_t offset = 0; offset < length;) {
  const size_t count = std::min(partSize, length-offset);
  const ChunkMetadata part{offset,length,hex};
  bool ack = false;
  for (unsigned attempt = 0; attempt < 3 && scanScope() && nowUTC() < deadline; ++attempt) {
   const int status = request(partPath,bytes+offset,count,nonce,id,reply,false,false,false,&part);
   if (status == 200) {
    cJSON* root = parseJSON(reply);
    const auto* next = unique(unique(root,"data"),"next_offset");
    ack = cJSON_IsNumber(next) && next->valuedouble == static_cast<double>(offset+count);
    deleteJSON(root); cJSON_Delete(root);
    break;
   }
   if (status > 0 && status != 408 && status < 500) return status;
   delay(200);
  }
  if (!ack) return -1;
  offset += count;
 }
 if (!scanScope() || nowUTC() >= deadline) return -1;
 // Finalization consumes the challenge once. An ambiguous response uses GET receipt.
 return request(path+"/finish",nullptr,0,nonce,id,reply,false,false,false,nullptr,true);
}

int captureOnce(bool automatic=false){
 if(!stillReady()){Serial.println("ERR UNCONFIGURED_OR_SECURITY_BLOCKED");return -1;}
 if(!automatic){
  if((int32_t)(millis()-nextCapture)<0){Serial.println("ERR COOLDOWN");return -1;}
  nextCapture=millis()+91000;
 }
 if(!networkReady()||(automatic&&!scanScope()))return -1;
 transportHeap("wifi_ready");
 static Reply reply;reply.reset();char id[37]={},nonce[44]={};
 struct Cleanup{Reply&r;char*i;char*n;~Cleanup(){r.reset();fl::wipe(i,37);fl::wipe(n,44);stillReady();}}cleanup{reply,id,nonce};
 String base=String("/api/v1/devices/")+provision.config().device;
 int code=request(base+"/capture-challenges",nullptr,0,nullptr,nullptr,reply);
 if(code!=201){
  Serial.printf("ERR CHALLENGE_HTTP status=%d\n",code>0?code:0);
  if(automatic&&code==409){
   cJSON*errorRoot=parseJSON(reply);
   const bool closed=fl::same(text(unique(errorRoot,"error"),"code"),"DEVICE_SESSION_UNAVAILABLE");
   deleteJSON(errorRoot);cJSON_Delete(errorRoot);
   if(closed)return 409;
  }
  return -1;
 }
 cJSON*root=parseJSON(reply),*data=unique(root,"data"),*limit=unique(data,"max_bytes");
 const char*cid=text(data,"challenge_id"),*secret=text(data,"nonce"),*session=text(data,"session_id"),*expires=text(data,"expires_at");
 uint64_t deadline=fl::utcMillis(expires);
 bool valid=cJSON_IsNumber(limit)&&limit->valuedouble==fl::MAX_JPEG&&fl::challenge(cid,secret,session,fl::MAX_JPEG,deadline,nowUTC());
 if(pilot.enabled)valid=valid&&pilot.matches(text(data,"pilot_id"),text(data,"notice_digest"),text(data,"data_class"),nowUTC());
 if(valid){memcpy(id,cid,36);memcpy(nonce,secret,43);}deleteJSON(root);cJSON_Delete(root);reply.reset();
 if(!valid){Serial.println("ERR INVALID_CHALLENGE");return -1;}
 if(!stillReady()||(automatic&&!scanScope())||nowUTC()>=deadline||!cameraStart())return -1;
 transportHeap("camera_ready");
 struct CameraCleanup {
  bool active = true;
  bool release() {
   if (!active) return true;
   active = false;
   const esp_err_t result = esp_camera_deinit();
   Serial.printf("CAMERA_DIAG event=deinit tick_ms=%lu code=%d\n",
    static_cast<unsigned long>(millis()), static_cast<int>(result));
   transportHeap("camera_released");
   return result == ESP_OK;
  }
  ~CameraCleanup() { release(); }
 } cameraCleanup;
 if (!discardStartupFrames()) {
  Serial.println("ERR CAMERA_SETTLE");
  return -1;
 }
 if (!stillReady() || (automatic && !scanScope()) || nowUTC() >= deadline) return -1;
 const uint32_t frameStart = millis();
 camera_fb_t* frame = esp_camera_fb_get();
 const uint32_t acquired = millis();
 Serial.printf("FRAME_DIAG event=acquire ok=%u tick_ms=%lu elapsed_ms=%lu\n", frame ? 1u : 0u,
  static_cast<unsigned long>(acquired), static_cast<unsigned long>(acquired - frameStart));
 struct FrameCleanup {
  camera_fb_t* p;
  uint32_t acquired;
  void release() {
   if (!p) return;
   if (p->buf && p->len) fl::wipe(p->buf, p->len);
   esp_camera_fb_return(p);
   p = nullptr;
   const uint32_t released = millis();
   Serial.printf("FRAME_DIAG event=release tick_ms=%lu held_ms=%lu\n",
    static_cast<unsigned long>(released), static_cast<unsigned long>(released - acquired));
  }
  ~FrameCleanup() { release(); }
 } frameCleanup{frame, acquired};
 if (!frame || frame->format != PIXFORMAT_JPEG || frame->width != 640 ||
     frame->height != 480 || !fl::jpeg(frame->buf, frame->len)) {
  Serial.println("ERR INVALID_JPEG");
  return -1;
 }
 const size_t jpegLength = frame->len;
 struct JPEGCopy {
  uint8_t* data;
  const size_t length;
  void release() {
   if (!data) return;
   fl::wipe(data, length);
   heap_caps_free(data);
   data = nullptr;
  }
  ~JPEGCopy() { release(); }
 } jpeg{static_cast<uint8_t*>(heap_caps_malloc(jpegLength, MALLOC_CAP_SPIRAM | MALLOC_CAP_8BIT)), jpegLength};
 if (!jpeg.data) {
  Serial.println("ERR JPEG_COPY_ALLOC");
  return -1;
 }
 memcpy(jpeg.data, frame->buf, jpeg.length);
 uint8_t originalHash[32] = {}, copiedHash[32] = {};
 const bool sameJPEG = jpeg.length == frame->len &&
  mbedtls_sha256(frame->buf, frame->len, originalHash, 0) == 0 &&
  mbedtls_sha256(jpeg.data, jpeg.length, copiedHash, 0) == 0 &&
  memcmp(originalHash, copiedHash, sizeof(originalHash)) == 0;
 fl::wipe(originalHash, sizeof(originalHash));
 fl::wipe(copiedHash, sizeof(copiedHash));
 if (!sameJPEG) {
  Serial.println("ERR JPEG_COPY_INTEGRITY");
  return -1;
 }
 frameCleanup.release();
 if (!cameraCleanup.release()) return -1;
 if (!stillReady() || (automatic && !scanScope()) || nowUTC() >= deadline) {
  Serial.println("ERR CHALLENGE_EXPIRED");
  return -1;
 }
 Serial.printf("TRANSPORT_FRAME jpeg_bytes=%u width=640 height=480\n", static_cast<unsigned>(jpeg.length));
 transportHeap("frame_ready");
 const uint64_t uploadAt = nowUTC();
 Serial.printf("TRANSPORT_CHALLENGE remaining_ms=%lu\n",
  static_cast<unsigned long>(deadline > uploadAt ? deadline - uploadAt : 0));
 String path = base + "/captures/" + id;
 const int post = automatic ? sendCaptureParts(path,jpeg.data,jpeg.length,nonce,id,deadline,reply) :
                              request(path,jpeg.data,jpeg.length,nonce,id,reply);
 jpeg.release();
 code = post;
 if (needsReceiptRecovery(post) && stillReady() && (!automatic || scanScope())) {
  code = request(path, nullptr, 0, nullptr, nullptr, reply, true); // One GET only. Never replay the POST.
 }
 showReceipt(reply,code);
 return post;
}
bool scanScope(){
 return stillReady()&&pilot.active(nowUTC())&&(fl::same(pilot.mode,"OFFLINE_SCOPED_FIXTURE")||fl::same(pilot.mode,"HUMAN_PILOT_STAGING"));
}
void automaticScanTick(){
 if(scan.state==fl::ScanSchedule::DISARMED)return;
 if(!scanScope()){scan.stop();closeTransport();Serial.println("SCAN_DISARMED scope_inactive");return;}
 if(!scan.due(millis()))return;
 if(scan.state==fl::ScanSchedule::SCANNING){
  const int code=captureOnce(true);
  if(!scanScope())return;
  if(code==200||code==422)scan.scanning(millis());
  else if(code==409){closeTransport();scan.standby(millis());Serial.println("SCAN_STANDBY session_unavailable");}
  else {scan.failure(millis());Serial.println("SCAN_BACKOFF capture_failed");}
  return;
 }
 if(!networkReady()){if(scanScope())scan.failure(millis());return;}
 static Reply reply;
 const auto path=String("/api/v1/devices/")+provision.config().device+"/scan-status";
 const int code=request(path,nullptr,0,nullptr,nullptr,reply,false,true);
 if(!scanScope()){reply.reset();return;}
 if(code==200){
  cJSON*root=parseJSON(reply);
  cJSON*active=unique(unique(root,"data"),"session_open");
  if(cJSON_IsTrue(active)){scan.scanning(millis(),false);Serial.println("SCAN_ACTIVE session_open");}
  else if(cJSON_IsFalse(active))scan.standby(millis());
  else scan.failure(millis());
  deleteJSON(root);cJSON_Delete(root);
 }else scan.failure(millis());
 reply.reset();
}

void status(){bool scoped=pilot.active(nowUTC());Serial.printf("STATUS synthetic_only=%u pilot_scope_armed=%u mode=%s security_ready=%u configured=%u provisioning=%u camera_idle=1\n",scoped?0:1,scoped?1:0,scoped?pilot.mode:"SYNTHETIC_ONLY",storageSafe?1:0,provision.ready()?1:0,provision.armed()?1:0);}
// Public scope is armed explicitly over the local operator channel, RAM only.
// This is never participant consent or backend authorization. Default is synthetic.
void setPilot(){
 char id[37]={},notice[65]={},mode[32]={},extra=0;unsigned long long expiry=0;
 int count=sscanf(command+6,"%36s %64s %31s %llu %c",id,notice,mode,&expiry,&extra);
 bool digest=strlen(notice)==64;for(unsigned i=0;digest&&i<64;i++)digest=(notice[i]>='0'&&notice[i]<='9')||(notice[i]>='a'&&notice[i]<='f');
 bool ok=count==4&&stillReady()&&fl::uuid(id)&&digest&&(fl::same(mode,"OFFLINE_SCOPED_FIXTURE")||fl::same(mode,"HUMAN_PILOT_STAGING"))&&expiry>nowUTC()&&expiry<=nowUTC()+900000;
 scan.stop();closeTransport();pilot.reset();if(ok){memcpy(pilot.id,id,sizeof(id));memcpy(pilot.notice,notice,sizeof(notice));memcpy(pilot.mode,mode,sizeof(mode));pilot.expires=expiry;pilot.enabled=true;}
 fl::wipe(id,sizeof(id));fl::wipe(notice,sizeof(notice));fl::wipe(mode,sizeof(mode));Serial.println(ok?"PILOT_SCOPE_RAM_ARMED; backend admission still required":"ERR PILOT_SCOPE");
}
void cameraLab(const char* args) {
 static uint32_t lastEnd = 0;
 unsigned profile=0,count=0;
 char extra=0;
 if (sscanf(args,"%u %u %c",&profile,&count,&extra)!=2 || profile>6 || count<1 || count>3 ||
     (lastEnd && millis()-lastEnd<3000) || provision.ready() || provision.armed() ||
     pilot.enabled || scan.state!=fl::ScanSchedule::DISARMED || WiFi.getMode()!=WIFI_OFF) {
  Serial.println("ERR CAMLAB_GUARD"); return;
 }
 const uint32_t started=millis();
 if (!cameraStart(profile==0?500:0)) return;
 struct CameraLabCleanup {
  uint32_t& stop;
  ~CameraLabCleanup(){ esp_camera_deinit(); stop=millis(); }
 } cleanup{lastEnd};
 sensor_t* s=esp_camera_sensor_get();
 int configured=0;
 if(profile==4) configured=s->set_ae_level(s,-1);
 if(profile==5) configured=s->set_reg(s,0x3a18,0x3ff,0x80); // OV5640 gain uses 4 fractional bits.
 if(profile==6) configured=s->set_wb_mode(s,1);
 if(configured){Serial.println("ERR CAMLAB_SETTING");return;}
 if(profile>=2)delay(profile==2?900:500);
 if(profile>=3&&!discardStartupFrames()){Serial.println("ERR CAMLAB_TIMEOUT");return;}
 for(unsigned index=0;index<count;++index){
  const uint32_t begin=millis();
  if(begin-started>12500){Serial.println("ERR CAMLAB_DEADLINE");return;}
  camera_fb_t* frame=esp_camera_fb_get();
  if(!frame){Serial.println("ERR CAMLAB_TIMEOUT");return;}
  uint8_t hash[32]={};
  if(frame->width!=640 || frame->height!=480 || frame->len>32768 || !fl::jpeg(frame->buf,frame->len) ||
     mbedtls_sha256(frame->buf,frame->len,hash,0)!=0){
   esp_camera_fb_return(frame);Serial.println("ERR CAMLAB_JPEG");return;
  }
  const int aeBits=s->get_reg(s,0x3503,255);
  const int aeHi=s->get_reg(s,0x3500,15);
  const int aeMid=s->get_reg(s,0x3501,255);
  const int aeLo=s->get_reg(s,0x3502,255);
  const int gainHi=s->get_reg(s,0x350a,3);
  const int gainLo=s->get_reg(s,0x350b,255);
  const int awb=s->get_reg(s,0x3406,1);
  const int ceiling=s->get_reg(s,0x3a18,0x3ff);
  Serial.printf("CAMLAB %u %u %u %lu %lu %d %d %d %d %d ",
   index+1,profile,static_cast<unsigned>(frame->len),
   static_cast<unsigned long>(millis()-started),static_cast<unsigned long>(millis()-begin),
   aeBits,(aeHi<0||aeMid<0||aeLo<0)?-1:(aeHi<<16)|(aeMid<<8)|aeLo,
   (gainHi<0||gainLo<0)?-1:(gainHi<<8)|gainLo,awb,ceiling);
  for(const auto byte:hash)Serial.printf("%02x",byte);
  Serial.println();
  Serial.write(frame->buf,frame->len);
  Serial.println();
  fl::wipe(frame->buf,frame->len);
  esp_camera_fb_return(frame);
 }
 Serial.println("CAMLAB_DONE");
}
void dispatch(){
 if(!strcmp(command,"status"))status();
 else if(!strcmp(command,"logout")){clearSession();Serial.println("SESSION_CLEARED; backend token requires authorized revoke/rotation separately");}
 else if(!strcmp(command,"provision begin")){clearSession();fl::Result r=provision.begin(millis(),storageSafe);Serial.println(r==fl::ARMED?"PROVISION_WINDOW seconds=60":"ERR SECURITY_BLOCKED_SDK_POLICY; no credentials accepted");}
 else if(!strncmp(command,"pilot ",6))setPilot();
 else if(!strcmp(command,"capture")){if(scan.state==fl::ScanSchedule::DISARMED&&scanScope())captureOnce();else Serial.println("ERR SCAN_MODE");}
 else if(!strcmp(command,"scan arm")){if(scanScope()){scan.arm(millis());Serial.println("SCAN_STANDBY armed");}else Serial.println("ERR SCAN_SCOPE");}
 else if(!strcmp(command,"scan stop")){scan.stop();closeTransport();Serial.println("SCAN_DISARMED operator");}
 else if(!strncmp(command,"cam-lab ",8)) cameraLab(command+8);
 else if(!strcmp(command,"wifi-check")){
  if(networkReady()){
   const IPAddress ip=WiFi.localIP();
   Serial.printf("TRANSPORT_WIFI ip=%u.%u.%u.%u rssi=%d\n",ip[0],ip[1],ip[2],ip[3],(int)WiFi.RSSI());
   transportHeap("wifi_check");
  }
 }
 else if(!strcmp(command,"psram-info"))Serial.printf("PSRAM found=%u total=%lu free=%lu\n",psramFound()?1u:0u,(unsigned long)ESP.getPsramSize(),(unsigned long)ESP.getFreePsram());
 else if(!strncmp(command,"time ",5)&&strlen(command+5)==10){bool ok=true;for(unsigned i=5;i<15;i++)if(command[i]<'0'||command[i]>'9')ok=false;long long t=atoll(command+5);if(ok&&t>=1767225600LL&&t<4102444800LL){timeval v={(time_t)t,0};settimeofday(&v,nullptr);Serial.println("UTC_SET_BY_OPERATOR");}else Serial.println("ERR TIME");}
 else Serial.println("ERR COMMAND");
}
void setup(){
 Serial.begin(115200);
 const esp_reset_reason_t reset=esp_reset_reason();
 Serial.printf("BOOT_DIAG reset_reason=%d brownout=%u power_glitch=%u\n",static_cast<int>(reset),
  reset==ESP_RST_BROWNOUT?1u:0u,reset==ESP_RST_PWR_GLITCH?1u:0u);
 wifiEvents=xQueueCreateStatic(16,sizeof(WifiSample),wifiQueueStorage,&wifiQueueState);
 if(wifiEvents)WiFi.onEvent(logWifiEvent);
 WiFi.persistent(false);storageSafe=sdkStorageSafe()&&(nvs_flash_init()==ESP_OK);
 Serial.println("FaceLink ESP32 Session Scanner Persistent HTTPS; SYNTHETIC DEFAULT; pilot scope disabled; camera/network idle");status();
 if(!storageSafe)Serial.println("SECURITY_BLOCKED_SDK_POLICY; operational provisioning disabled");
}
void loop(){
 fl::Result t=provision.tick(millis());if(t==fl::WINDOW_EXPIRED||t==fl::SECRET_EXPIRED){scan.stop();disconnectRAM();pilot.reset();Serial.println("SESSION_TIMEOUT_CLEARED");}
 while(Serial.available()){
  uint8_t b=(uint8_t)Serial.read();
  if(provision.armed()){fl::Result r=provision.feed(b,millis());if(r==fl::ACCEPTED)Serial.println("PROVISIONED_RAM; expires<=900s");else if(r>=fl::WINDOW_EXPIRED){clearSession();Serial.println("ERR PROVISION_REJECTED");}continue;}
  if(b=='\r'){continue;}
  if(b=='\n'){if(commandOverflow)Serial.println("ERR COMMAND_TOO_LONG");else if(commandUsed){command[commandUsed]=0;dispatch();}fl::wipe(command,sizeof(command));commandUsed=0;commandOverflow=false;}
  else if(!commandOverflow){if(b<32||b>126||commandUsed>=sizeof(command)-1)commandOverflow=true;else command[commandUsed++]=(char)b;}
 }
 drainWifiEvents();
 automaticScanTick();
 delay(20);
}
