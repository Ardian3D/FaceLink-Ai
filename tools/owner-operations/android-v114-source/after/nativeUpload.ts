import { dynamicEndpoint, konfigurasiApi } from "@/features/api/config";
import { NativeModules } from "react-native";
import { hasilUploadNative } from "./api";
import { captureMode } from "./captureMode";
import type { EnrollmentView, HasilEnrollment } from "./model";

export type NativeUploadReceipt = {
  generation: number; frameId: string; width: number; height: number;
  jpegBytes: number; exif: false; status: "CONSUMED"; consumed: true;
  httpStatus: number; body: string;
};

/** No camera bytes enter JS. Missing bridge/config fails closed, never uses fixture. */
export async function uploadCamera(
  generation: number, handle: string, token: string, consentId: string,
  signal: AbortSignal
): Promise<{ receipt: NativeUploadReceipt | null; result: HasilEnrollment<EnrollmentView> }> {
  const bridge = NativeModules.FaceLinkCaptureLive;
  const base = dynamicEndpoint
    ? (konfigurasiApi.ok ? konfigurasiApi.baseUrl : null)
    : process.env.EXPO_PUBLIC_FACELINK_API_BASE_URL;
  if (captureMode !== "CAMERA_STAGING_NONHUMAN" || !base ||
      (!dynamicEndpoint && base !== "https://127.0.0.1:8845" && base !== "https://api.facelink.online") ||
      typeof bridge?.consumeAndUpload !== "function") {
    return { receipt: null, result: { ok: false, error: { kind: "unavailable", code: "CAMERA_UNAVAILABLE" } } };
  }
  if (signal.aborted) return { receipt: null, result: { ok: false, error: { kind: "cancelled" } } };
  const cancel = () => { void bridge.cancel().catch(() => {}); };
  signal.addEventListener("abort", cancel, { once: true });
  try {
    const receipt: NativeUploadReceipt = await bridge.consumeAndUpload(
      generation, handle, `${base}/api/v1/me/face-enrollment-submissions`, token, consentId
    );
    if (signal.aborted) return { receipt: null, result: { ok: false, error: { kind: "cancelled" } } };
    if (!receipt || receipt.generation !== generation || receipt.status !== "CONSUMED" ||
        receipt.consumed !== true || receipt.exif !== false || typeof receipt.frameId !== "string" ||
        ![receipt.width, receipt.height, receipt.jpegBytes].every(v => Number.isInteger(v) && v > 0) ||
        receipt.width > 4096 || receipt.height > 4096 || receipt.jpegBytes >= 1_048_576 ||
        !Number.isInteger(receipt.httpStatus) || typeof receipt.body !== "string" || receipt.body.length > 65_536) {
      return { receipt: null, result: { ok: false, error: { kind: "unknown", code: "CAMERA_RECEIPT_INVALID" } } };
    }
    return { receipt, result: hasilUploadNative(receipt.httpStatus, receipt.body) };
  } catch (error) {
    const code = (error as { code?: string })?.code;
    return { receipt: null, result: { ok: false, error: {
      kind: signal.aborted ? "cancelled" : code === "E_CAPTURE_UPLOAD_TLS" ? "tls" : "network",
    } } };
  } finally {
    signal.removeEventListener("abort", cancel);
  }
}
