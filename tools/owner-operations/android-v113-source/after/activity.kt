package ai.facelink.app

import android.app.Activity
import android.app.AlertDialog
import android.content.Intent
import android.os.Bundle
import android.os.Process
import android.view.WindowManager
import android.text.InputFilter
import android.widget.EditText
import android.widget.Toast
import ai.facelink.capturehost.BackendEndpoint

class EndpointProvisionActivity : Activity() {
    override fun onCreate(state: Bundle?) {
        super.onCreate(state)
        window.addFlags(WindowManager.LayoutParams.FLAG_SECURE)
        when (intent.action) {
            "ai.facelink.app.PROVISION_ENDPOINT" -> confirmProfile(intent.getStringExtra("signed_profile").orEmpty())
            "ai.facelink.app.IMPORT_ENDPOINT" -> showImport()
            else -> finish()
        }
    }

    private fun showImport() {
        val input = EditText(this).apply {
            hint = "Tempel profil bertanda tangan"
            contentDescription = "Profil server HTTPS"
            filters = arrayOf(InputFilter.LengthFilter(6000))
            minLines = 2
            maxLines = 4
        }
        AlertDialog.Builder(this)
            .setTitle("Atur server HTTPS")
            .setMessage("Tempel profil server terbaru dari operator FaceLink.")
            .setView(input)
            .setNegativeButton("Batal") { _, _ -> finish() }
            .setPositiveButton("Periksa profil") { _, _ -> confirmProfile(input.text.toString().trim()) }
            .setOnCancelListener { finish() }
            .show()
    }

    private fun confirmProfile(raw: String) {
        val profile = runCatching { BackendEndpoint.parse(this, raw, true) }.getOrNull()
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
