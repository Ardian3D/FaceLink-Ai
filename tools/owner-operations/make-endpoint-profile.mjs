import { createPrivateKey, createPublicKey, sign, verify, X509Certificate } from "node:crypto";
import { readFileSync, writeFileSync } from "node:fs";
import { isIPv4 } from "node:net";

const [ip, leafPath, leafKeyPath, caPath, outPath] = process.argv.slice(2);
if (!ip || !isIPv4(ip) || !leafPath || !leafKeyPath || !caPath || !outPath) {
  throw new Error("Expected IPv4, server leaf path, server leaf key path, public CA path, and output path.");
}
const [first, second] = ip.split(".").map(Number);
if (first !== 10 && !(first === 172 && second >= 16 && second <= 31) && !(first === 192 && second === 168)) {
  throw new Error("Only a private IPv4 is eligible.");
}
const leaf = new X509Certificate(readFileSync(leafPath));
const ca = new X509Certificate(readFileSync(caPath));
const now = Date.now();
const eligible = (cert) => Date.parse(cert.validFrom) <= now && now <= Date.parse(cert.validTo);
if (!ca.ca || leaf.ca || !eligible(ca) || !eligible(leaf) ||
    !leaf.checkIssued(ca) || !leaf.verify(ca.publicKey) ||
    leaf.checkIP(ip) !== ip || !leaf.keyUsage?.includes("1.3.6.1.5.5.7.3.1")) {
  throw new Error("Leaf or CA failed certificate validation.");
}
const key = createPrivateKey(readFileSync(leafKeyPath));
if (key.asymmetricKeyType !== "rsa" ||
    !createPublicKey(key).export({ type: "spki", format: "der" }).equals(leaf.publicKey.export({ type: "spki", format: "der" }))) {
  throw new Error("Leaf key does not match the approved RSA certificate.");
}
const origin = "https://" + ip + ":8844";
const issued = Math.floor(now / 1000);
const data = Buffer.from(["FaceLink endpoint v1", "ai.facelink.app", origin, issued].join("\n"), "ascii");
const proof = sign("sha256", data, key);
if (!verify("sha256", data, leaf.publicKey, proof) || verify("sha256", Buffer.concat([data, Buffer.from("0")]), leaf.publicKey, proof)) {
  throw new Error("Provisioning signature verification failed.");
}
writeFileSync(outPath, [data, leaf.raw, proof].map((bytes) => bytes.toString("base64url")).join("."), { flag: "wx" });
console.log(JSON.stringify({origin, signed: true, testedTamperRejection: true, installWindowSeconds: 600}));
