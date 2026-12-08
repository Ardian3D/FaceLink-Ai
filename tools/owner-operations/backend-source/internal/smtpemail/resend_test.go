package smtpemail

import "testing"

func TestResendSMTPConfigurationIsExplicitAndOffline(t *testing.T) {
 c:=Config{Host:"smtp.resend.com",Port:587,Username:"resend",AuthSecret:"OFFLINE_TEST_PLACEHOLDER",From:"support@facelink.online",ReplyTo:"support@facelink.online",AllowedFromDomains:[]string{"facelink.online"}}
 if _,e:=New(c);e!=nil{t.Fatal("documented Resend configuration rejected")}
 for name,mutate:=range map[string]func(*Config){
  "different_host":func(v *Config){v.Host="smtp.other.invalid"},
  "different_username":func(v *Config){v.Username="arbitrary"},
  "no_verified_domain":func(v *Config){v.AllowedFromDomains=nil},
  "plaintext_port":func(v *Config){v.Port=25},
  "username_injection":func(v *Config){v.Username="resend\r\nX-Fake: yes"},
  "empty_secret":func(v *Config){v.AuthSecret=""},
 }{t.Run(name,func(t *testing.T){v:=c;mutate(&v);if _,e:=New(v);e==nil{t.Fatal("unsafe configuration accepted")}})}
}
