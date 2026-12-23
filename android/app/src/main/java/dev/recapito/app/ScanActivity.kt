package dev.recapito.app

import android.content.Context
import android.graphics.Canvas
import android.graphics.Color
import android.graphics.Paint
import android.graphics.Path
import android.util.AttributeSet
import com.journeyapps.barcodescanner.CaptureActivity
import com.journeyapps.barcodescanner.DecoratedBarcodeView
import com.journeyapps.barcodescanner.ScanOptions
import com.journeyapps.barcodescanner.ViewfinderView

/** The pairing scanner: upright (set in the manifest), a square frame, QR codes only. */
class ScanActivity : CaptureActivity() {
    private lateinit var scanner: DecoratedBarcodeView

    override fun initializeContent(): DecoratedBarcodeView {
        setContentView(R.layout.scan)
        scanner = findViewById(R.id.scanner)
        return scanner
    }

    override fun onResume() {
        // The library focuses once every two seconds by default; this keeps the camera focusing by itself.
        // Set before super opens the camera, and after onCreate, which replaces the settings.
        scanner.cameraSettings.isContinuousFocusEnabled = true
        super.onResume()
    }

    companion object {
        fun options(): ScanOptions = ScanOptions()
            .setCaptureActivity(ScanActivity::class.java)
            .setDesiredBarcodeFormats(ScanOptions.QR_CODE)
            .setOrientationLocked(false) // the manifest already keeps it upright
            .setPrompt("Point the camera at the pairing QR code")
            .setBeepEnabled(false)
    }
}

/** The library's dimmed surround, with the corners of the square marked instead of a barcode line across it. */
class ScanFrameView(context: Context, attrs: AttributeSet?) : ViewfinderView(context, attrs) {
    private val density = resources.displayMetrics.density
    private val corners = Path()
    private val stroke = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        color = Color.WHITE
        style = Paint.Style.STROKE
        strokeWidth = 4 * density
        strokeJoin = Paint.Join.ROUND
        strokeCap = Paint.Cap.ROUND
    }

    override fun onDraw(canvas: Canvas) {
        super.onDraw(canvas)
        val f = framingRect ?: return
        val arm = 32 * density
        val l = f.left.toFloat(); val t = f.top.toFloat(); val r = f.right.toFloat(); val b = f.bottom.toFloat()
        corners.rewind()
        for ((x, y) in listOf(l to t, r to t, r to b, l to b)) {
            val dx = if (x == l) arm else -arm
            val dy = if (y == t) arm else -arm
            corners.moveTo(x + dx, y); corners.lineTo(x, y); corners.lineTo(x, y + dy)
        }
        canvas.drawPath(corners, stroke)
    }
}
