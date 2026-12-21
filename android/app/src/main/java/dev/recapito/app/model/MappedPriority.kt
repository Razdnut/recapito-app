package dev.recapito.app.model

enum class MappedPriority(val rank: Int, val wireName: String) {
    MIN(1, "min"),
    LOW(2, "low"),
    DEFAULT(3, "default"),
    HIGH(4, "high"),
    URGENT(5, "urgent");

    companion object {
        fun fromWireName(value: String): MappedPriority =
            entries.firstOrNull { it.wireName == value } ?: DEFAULT
    }
}
