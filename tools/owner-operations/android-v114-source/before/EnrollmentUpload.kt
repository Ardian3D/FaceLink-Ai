package ai.facelink.capturehost

import com.margelo.nitro.camera.facedetector.Cam02FrameStore
import com.margelo.nitro.camera.facedetector.CaptureFailure
import com.margelo.nitro.camera.facedetector.ConsumeReceipt
import okhttp3.Call
import okhttp3.OkHttpClient
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody
import java.util.UUID
import java.util.concurrent.TimeUnit

/** No files, gallery, raw JPEG bridge values, redirects, retries or TLS overrides.
 * Capture bytes are released before network I/O; one bounded native copy is wiped
 * when the call returns. Transport/OS copies are not claimed to be securely erased.
 * This build is authorized for non-human targets only, not production biometrics.
 */
internal class EnrollmentUpload {
  data class Result(val receipt: ConsumeReceipt, val status: Int, val body: String)
  private class Job { @Volatile var cancelled = false; @Volatile var call: Call? = null }
  private val lock = Any()
  private var active: Job? = null
  private val client = BackendEndpoint.enforceOn(OkHttpClient.Builder()).callTimeout(15, TimeUnit.SECONDS)
    .connectTimeout(5, TimeUnit.SECONDS).readTimeout(10, TimeUnit.SECONDS)
    .writeTimeout(10, TimeUnit.SECONDS).followRedirects(false).followSslRedirects(false)
    .retryOnConnectionFailure(false).build()

  fun cancel() = synchronized(lock) { active?.let { it.cancelled = true; it.call?.cancel() }; Unit }

  fun submit(owner: Cam02FrameStore.Sink, generation: Double, handle: String, url: String, token: String, consent: String,
             requireForeground: () -> Unit): Result {
    // Exact destination protects session credentials from arbitrary bridge URLs.
    val origin = BackendEndpoint.current()?.origin
    if (origin == null || url != "$origin/api/v1/me/face-enrollment-submissions" ||
        token.length !in 16..4096 || token.any { it <= ' ' || it == '\u007f' } ||
        !consent.matches(Regex("[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}"))) {
      throw CaptureFailure("E_CAPTURE_UPLOAD_ARGUMENTS")
    }
    val job = Job()
    synchronized(lock) { if (active != null) throw CaptureFailure("E_CAPTURE_BUSY"); active = job }
    var jpeg: ByteArray? = null
    try {
      requireForeground()
      val receipt = Cam02FrameStore.consumeForEnrollment(generation, handle, owner) { buffer ->
        if (job.cancelled || buffer.remaining() !in 1..1_048_575) throw CaptureFailure("E_CAPTURE_CANCELLED")
        jpeg = ByteArray(buffer.remaining()).also { buffer.get(it) }
      }
      requireForeground()
      if (job.cancelled) throw CaptureFailure("E_CAPTURE_CANCELLED")
      val request = Request.Builder().url(url).header("Authorization", "Bearer $token")
        .header("X-Consent-Id", consent).header("Idempotency-Key", UUID.randomUUID().toString())
        .header("Cache-Control", "no-store").post(jpeg!!.toRequestBody("image/jpeg".toMediaType())).build()
      val call = client.newCall(request)
      synchronized(lock) { job.call = call; if (job.cancelled) call.cancel() }
      call.execute().use { response ->
        val body = response.body ?: throw CaptureFailure("E_CAPTURE_UPLOAD_RESPONSE")
        // Read one bounded metadata response, never image content.
        val bytes = body.byteStream().use { stream ->
          val output = java.io.ByteArrayOutputStream()
          val chunk = ByteArray(4096)
          while (output.size() <= 65_536) {
            val count = stream.read(chunk, 0, minOf(chunk.size, 65_537 - output.size()))
            if (count < 0) break
            output.write(chunk, 0, count)
          }
          output.toByteArray()
        }
        if (bytes.size > 65_536) throw CaptureFailure("E_CAPTURE_UPLOAD_RESPONSE")
        requireForeground()
        if (job.cancelled) throw CaptureFailure("E_CAPTURE_CANCELLED")
        return Result(receipt, response.code, bytes.toString(Charsets.UTF_8))
      }
    } finally {
      job.call?.cancel()
      jpeg?.fill(0)
      synchronized(lock) { if (active === job) active = null }
    }
  }
}
