import { Camera, Cloud, Code2, Cpu, Database, GraduationCap, Mail, ScanFace, Fingerprint, Send, Smartphone } from 'lucide-react'
import type { Component } from './contracts'

export const topology = {
  users: { title:'Android Users', sub:'Student · Lecturer · Admin', icon:Smartphone, group:'Client', x:0,y:35, detail:'Registered accounts, authenticated sessions and activity are tracked separately.' },
  session: { title:'Academic Session', sub:'Class lifecycle', icon:GraduationCap, group:'Client', x:0,y:190, detail:'The Go backend determines when a class session is open.' },
  device: { title:'ESP32-S3', sub:'Attendance terminal', icon:Cpu, group:'Edge', x:0,y:345, detail:'Presence is inferred only from a recent terminal heartbeat.' },
  camera: { title:'OV5640 Camera', sub:'JPEG capture', icon:Camera, group:'Edge', x:0,y:500, detail:'Capture metadata only. The preview in Demo is a synthetic illustration.' },
  api: { title:'Cloudflare Tunnel', sub:'Public API gateway', icon:Cloud, group:'Core', x:290,y:35, detail:'api.facelink.online · Internal tunnel and DNS health are unavailable without dedicated telemetry.' },
  go: { title:'Go Backend', sub:'Request orchestration', icon:Code2, group:'Core', x:290,y:253, detail:'Handles authentication, authorization, session validation and attendance decisions.' },
  sqlite: { title:'SQLite', sub:'Attendance engine', icon:Database, group:'Core', x:290,y:500, detail:'Attendance is confirmed by a transaction commit event from the backend.' },
  yunet: { title:'YuNet Detection', sub:'Face detection', icon:ScanFace, group:'Vision', x:580,y:142, detail:'Detection and quality gates determine whether recognition can proceed.' },
  sface: { title:'SFace Recognition', sub:'Similarity matching', icon:Fingerprint, group:'Vision', x:580,y:345, detail:'Similarity is compared with the reported threshold. Scores do not measure accuracy.' },
  otp: { title:'Resend', sub:'Email OTP', icon:Mail, group:'Delivery', x:870,y:35, detail:'Backend acceptance, provider acceptance and delivery are separate events.' },
  fcm: { title:'Firebase FCM', sub:'Push notifications', icon:Send, group:'Delivery', x:870,y:500, detail:'Device receipt requires separate telemetry from provider acceptance.' },
} satisfies Record<Component, { title:string; sub:string; icon:typeof Camera; group:string; x:number; y:number; detail:string }>
