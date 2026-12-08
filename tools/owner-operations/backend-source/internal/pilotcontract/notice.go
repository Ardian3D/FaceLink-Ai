package pilotcontract

import (
	"crypto/sha256"
	"encoding/hex"
)

const NoticeVersion = "human-pilot-draft-v1-NOT-ACTIVATED"
const NoticeText = `DRAF BELUM DIAKTIFKAN. FaceLink mengusulkan pilot demonstrasi akademik lokal untuk peserta dewasa yang sukarela. Tujuannya menguji enrollment dan presensi kelas, bukan penggunaan produksi atau pengawasan di luar pilot.
Persetujuan individual diperlukan sebelum kamera. Anda dapat menolak/menarik persetujuan dan meminta presensi manual tanpa penalti akademik. Preview bukan izin mengambil foto: satu foto hanya boleh diambil setelah tombol capture eksplisit.
Foto pending dan template numerik disimpan terenkripsi pada host staging lokal. Reviewer Admin yang ditetapkan hanya mengakses preview untuk review dalam scope pilot; Dosen melihat hasil presensi. Operator host yang berwenang tetap memiliki risiko akses teknis. Tidak ada pengiriman ke layanan cloud/LLM dalam kontrak pilot ini.
Rekomendasi yang belum disetujui: penggunaan berhenti ketika demo berakhir; data biometrik aktif dihapus paling lambat 24 jam setelahnya. Batas foto pending existing72jam tetap berlaku bila lebih dulu. Tidak ada backup biometrik otomatis. Jendela pilot, identitas reviewer/kontak, masa simpan metadata/audit, key recovery dan kebijakan backup wajib ditetapkan sebelum pemberitahuan final dapat digunakan.
Penarikan melalui aplikasi atau penanggung jawab segera menolak recognition, membatalkan pekerjaan, dan menjalankan deletion jobs. Status pending/gagal harus dilaporkan. Penghapusan row/file atau pembuangan kunci bukan jaminan erasure pada SSD, paging, dump, atau backup eksternal. Kehilangan kunci dapat mengharuskan pendaftaran ulang dengan consent baru.
Belum ada PAD/liveness. Foto/video tiruan dapat menipu; hasil salah cocok/tolak mungkin terjadi pada perubahan cahaya, sudut dan kacamata. Threshold0.60 belum dikalibrasi untuk manusia. Hasil tunggal tidak boleh dipakai sebagai dasar sanksi. Human processing tetap OFF sampai approval operator, consent peserta dan seluruh prasyarat teknis lengkap.`

func NoticeSHA256() string {
	sum := sha256.Sum256([]byte(NoticeText))
	return hex.EncodeToString(sum[:])
}
