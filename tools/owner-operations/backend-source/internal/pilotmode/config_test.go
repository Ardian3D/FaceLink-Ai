package pilotmode

import (
 "testing"
 "time"
)

func TestAdmissionConfigurationFailsClosed(t *testing.T) {
 if (Config{}).Validate()==nil {t.Fatal("zero config enabled")}
 now:=time.Date(2026,11,24,0,0,0,0,time.UTC)
 id:="11111111-1111-4111-8111-111111111111"
 base:=Config{Mode:Fixture,PilotID:id,ClassID:id,DeviceID:id,ReviewerID:id,NoticeText:"Nonhuman offline fixture only",KeyPolicy:"DPAPI_CURRENT_USER",NoBiometricBackup:true,Participants:[]string{id},StartsAt:now,EndsAt:now.Add(time.Hour),DeleteBy:now.Add(2*time.Hour),AuditRetentionDays:30,FixtureSHA256:[]string{"dummy-pin-not-used-for-processing"}}
 if base.Validate()!=nil{t.Fatal("fixture configuration rejected")}
 for _,change:=range []func(*Config){
  func(c *Config){c.Mode=Human},
  func(c *Config){c.OwnerApproved=true},
  func(c *Config){c.HumanEnabled=true},
  func(c *Config){c.NoBiometricBackup=false},
  func(c *Config){c.AuditRetentionDays=0},
  func(c *Config){c.DeleteBy=c.EndsAt.Add(25*time.Hour)},
  func(c *Config){c.Participants=[]string{"not-an-authorized-person"}},
  func(c *Config){c.LANBind="0.0.0.0:8846";c.LANApprovalReference="TEST_ONLY_NOT_AN_APPROVAL"},
  func(c *Config){c.LANBind="192.168.1.9:8846"},
  func(c *Config){c.LANBind="8.8.8.8:8846";c.LANApprovalReference="TEST_ONLY_NOT_AN_APPROVAL"},
 }{c:=base;change(&c);if c.Validate()==nil{t.Fatal("unsafe/incomplete config accepted")}}
}
