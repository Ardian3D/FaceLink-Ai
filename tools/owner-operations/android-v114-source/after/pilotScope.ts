
import { dynamicEndpoint, konfigurasiApi } from "@/features/api/config";

// Opt-in build capability is not pilot authorization. Only the CA-verified,
// authenticated server can admit a participant; default synthetic stays strict.
export function pilotCapable(): boolean {
  return process.env.EXPO_PUBLIC_FACELINK_PILOT_CAPABLE === "1" && (dynamicEndpoint ? konfigurasiApi.ok : (process.env.EXPO_PUBLIC_FACELINK_API_BASE_URL === "https://192.168.1.6:8844" || process.env.EXPO_PUBLIC_FACELINK_API_BASE_URL === "https://api.facelink.online"));
}
export function validScope(v: Record<string, unknown>): boolean {
  return pilotCapable() && v.synthetic_only === false && typeof v.pilot_scope === "string" && /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/i.test(v.pilot_scope) && ["OFFLINE_SCOPED_FIXTURE", "HUMAN_PILOT_STAGING"].includes(String(v.data_class));
}
export type EnrollmentDataMode = "synthetic" | "human" | "unverified";

export function enrollmentDataMode(v: { syntheticOnly: boolean; pilotScope?: string; dataClass?: string } | null): EnrollmentDataMode {
  if (!v || !admittedView(v)) return "unverified";
  if (v.syntheticOnly) return v.dataClass === undefined && v.pilotScope === undefined ? "synthetic" : "unverified";
  return v.dataClass === "HUMAN_PILOT_STAGING" ? "human" : "synthetic";
}

export function admittedView(v: { syntheticOnly: boolean; pilotScope?: string; dataClass?: string }): boolean {
  return v.syntheticOnly || validScope({ synthetic_only: false, pilot_scope: v.pilotScope, data_class: v.dataClass });
}
// Small bounded SHA-256 for notice integrity. No native secret/key processing.
export function noticeSHA256(text: string): string {
  const bytes: number[] = [];
  for (const c of encodeURIComponent(text).match(/%[0-9a-f]{2}|./gi) ?? []) bytes.push(c[0] === "%" ? parseInt(c.slice(1), 16) : c.charCodeAt(0));
  const bits = bytes.length * 8; bytes.push(128);
  while (bytes.length % 64 !== 56) bytes.push(0);
  for (let n = 7; n >= 0; n--) bytes.push(n < 4 ? (bits >>> (n * 8)) & 255 : 0);
  const k = [0x428a2f98,0x71374491,0xb5c0fbcf,0xe9b5dba5,0x3956c25b,0x59f111f1,0x923f82a4,0xab1c5ed5,0xd807aa98,0x12835b01,0x243185be,0x550c7dc3,0x72be5d74,0x80deb1fe,0x9bdc06a7,0xc19bf174,0xe49b69c1,0xefbe4786,0x0fc19dc6,0x240ca1cc,0x2de92c6f,0x4a7484aa,0x5cb0a9dc,0x76f988da,0x983e5152,0xa831c66d,0xb00327c8,0xbf597fc7,0xc6e00bf3,0xd5a79147,0x06ca6351,0x14292967,0x27b70a85,0x2e1b2138,0x4d2c6dfc,0x53380d13,0x650a7354,0x766a0abb,0x81c2c92e,0x92722c85,0xa2bfe8a1,0xa81a664b,0xc24b8b70,0xc76c51a3,0xd192e819,0xd6990624,0xf40e3585,0x106aa070,0x19a4c116,0x1e376c08,0x2748774c,0x34b0bcb5,0x391c0cb3,0x4ed8aa4a,0x5b9cca4f,0x682e6ff3,0x748f82ee,0x78a5636f,0x84c87814,0x8cc70208,0x90befffa,0xa4506ceb,0xbef9a3f7,0xc67178f2];
  const h = [0x6a09e667,0xbb67ae85,0x3c6ef372,0xa54ff53a,0x510e527f,0x9b05688c,0x1f83d9ab,0x5be0cd19];
  const r = (v: number, n: number) => (v >>> n) | (v << (32 - n));
  for (let offset = 0; offset < bytes.length; offset += 64) {
    const w = new Array<number>(64);
    for (let i = 0; i < 16; i++) w[i] = (((bytes[offset+i*4] ?? 0)<<24)|((bytes[offset+i*4+1] ?? 0)<<16)|((bytes[offset+i*4+2] ?? 0)<<8)|(bytes[offset+i*4+3] ?? 0)) >>> 0;
    for (let i = 16; i < 64; i++) w[i] = ((w[i-16] ?? 0)+(r((w[i-15] ?? 0),7)^r((w[i-15] ?? 0),18)^((w[i-15] ?? 0)>>>3))+(w[i-7] ?? 0)+(r((w[i-2] ?? 0),17)^r((w[i-2] ?? 0),19)^((w[i-2] ?? 0)>>>10))) >>> 0;
    let a=(h[0] ?? 0),b=(h[1] ?? 0),c=(h[2] ?? 0),d=(h[3] ?? 0),e=(h[4] ?? 0),f=(h[5] ?? 0),g=(h[6] ?? 0),j=(h[7] ?? 0);
    for (let i = 0; i < 64; i++) { const t1 = (j+(r(e,6)^r(e,11)^r(e,25))+((e&f)^(~e&g))+(k[i] ?? 0)+(w[i] ?? 0))>>>0, t2=((r(a,2)^r(a,13)^r(a,22))+((a&b)^(a&c)^(b&c)))>>>0; j=g;g=f;f=e;e=(d+t1)>>>0;d=c;c=b;b=a;a=(t1+t2)>>>0; }
    [a,b,c,d,e,f,g,j].forEach((v,i) => { h[i]=((h[i] ?? 0)+v)>>>0; });
  }
  return h.map(v=>v.toString(16).padStart(8,"0")).join("");
}
export function validNotice(version: unknown, digest: unknown, text: unknown): boolean {
  if (version === "synthetic-v1") return typeof digest === "string" && typeof text === "string";
  return version === "pilot-v1" && pilotCapable() && typeof text === "string" && text.length > 0 && text.length <= 32000 && typeof digest === "string" && /^[0-9a-f]{64}$/.test(digest) && noticeSHA256(text) === digest;
}
