package dev.recapito.app.net

import kotlin.random.Random

/**
 * Exponential reconnect delay with downward jitter. Jitter keeps many phones from reconnecting in
 * lockstep after a server restart; the cap bounds how long a recovered server waits for them.
 */
class Backoff(
    private val baseMillis: Long = 1_000,
    private val capMillis: Long = 60_000,
    private val jitter: Double = 0.2,
    private val random: Random = Random.Default,
) {
    var attempts = 0
        private set

    /** A delay in [(1 - jitter) * step, step], so the cap is a true ceiling. */
    fun next(): Long {
        val exp = baseMillis shl minOf(attempts, 20)
        attempts++
        val step = minOf(exp, capMillis)
        val spread = (step * jitter).toLong()
        return if (spread == 0L) step else step - random.nextLong(spread + 1)
    }

    fun reset() {
        attempts = 0
    }
}
