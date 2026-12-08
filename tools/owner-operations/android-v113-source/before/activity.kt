package ai.facelink.app

import android.app.Activity
import android.app.AlertDialog
import android.content.Intent
import android.os.Bundle
import android.os.Process
import android.view.WindowManager
import android.widget.Toast
import ai.facelink.capturehost.BackendEndpoint

class EndpointProvisionActivity : Activity() {
    override fun onCreate(state: Bundle?) {
        super.onCreate(state)
        window.addFlags(WindowManager.LayoutParams.FLAG_SECURE)
        val raw = intent.getStringExtra("signed_profile").orEmpty()
        val profile = if (intent.action == "ai.facelink.app.PROVISION_ENDPOINT") {
            runCatching { BackendEndpoint.parse(this, raw, true) }.getOrNull()
        } else null
        if (profile == null) {
            Toast.makeText(this, "Profil server tidak sah atau kedaluwarsa.", Toast.LENGTH_LONG).show()
            finish()
            return
        }
        AlertDialog.Builder(this)
            .setTitle("Ubah alamat server FaceLink")
            .setMessage("Profil resmi untuk ${profile.origin}. Login kembali diperlukan. Lanjutkan?")
            .setNegativeButton("Batal") { _, _ -> finish() }
            .setPositiveButton("Gunakan server") { _, _ ->
                val written = runCatching { BackendEndpoint.install(this, raw) }.isSuccess
                if (written) {
                    finishAffinity()
                    Process.killProcess(Process.myPid())
                } else {
                    Toast.makeText(this, "Profil ditolak atau sudah dipakai.", Toast.LENGTH_LONG).show()
                    finish()
                }
            }
            .setOnCancelListener { finish() }
            .show()
    }
}
