package dev.recapito.app.model

/** The formats an integration can be created with, in the order and with the names of the admin web app. */
enum class SourceProtocol(val id: String, val label: String, val summary: String) {
    Ntfy("ntfy", "ntfy", "Publish to a topic, as ntfy senders do."),
    Gotify("gotify", "Gotify", "For tools that send to a Gotify server."),
    Discord("discord", "Discord format", "For tools with a Discord webhook. It does not talk to Discord."),
    Slack("slack", "Slack format", "For Slack, Mattermost and Rocket.Chat webhooks. It does not talk to them."),
    Webhook("webhook", "Webhook", "For any service that can POST to an address."),
    Apprise("apprise", "Apprise", "For tools that send through Apprise."),
    Telegram("telegram", "Telegram format", "For tools that let you change the Telegram Bot API address."),
    ;

    val needsTopic get() = this == Ntfy

    companion object {
        fun of(id: String) = entries.firstOrNull { it.id == id } ?: Ntfy
    }
}

/** The server also refuses the names it keeps for its own addresses. */
fun validTopic(topic: String) = Regex("[A-Za-z0-9_-]{1,64}").matches(topic)

/** One line a sender's settings ask for. */
data class SenderSetting(val label: String, val value: String)

/** An integration just created. The credential exists only in this answer: the server keeps a hash. */
data class NewIntegration(val name: String, val protocol: SourceProtocol, val topic: String, val credential: String, val webhookUrl: String) {
    override fun toString() = "NewIntegration($name, ${protocol.id})"

    /** What to copy into the sender, the address first; [server] is the address this phone uses. */
    fun settings(server: String): List<SenderSetting> {
        val key = SenderSetting("Credential", credential)
        return when (protocol) {
            SourceProtocol.Ntfy -> listOf(SenderSetting("Address", "$server/$topic"), key)
            SourceProtocol.Gotify -> listOf(SenderSetting("Address", "$server/message"), key)
            // Apprise writes https as apprises:// and http as apprise://.
            SourceProtocol.Apprise -> listOf(
                SenderSetting("Apprise address", webhookUrl.replaceFirst("http", "apprise").replace("/notify/", "/")),
                SenderSetting("Web address", webhookUrl),
            )
            SourceProtocol.Telegram -> listOf(SenderSetting("Address", webhookUrl), SenderSetting("Bot token", credential))
            else -> listOf(SenderSetting("Address", webhookUrl))
        }
    }

    val hint get() = when (protocol) {
        SourceProtocol.Ntfy -> "Use the credential as the access token, or as the password with any user name."
        SourceProtocol.Gotify -> "Use the credential as the application token. A tool that asks for the server address wants it without /message."
        SourceProtocol.Telegram -> "Any chat ID is accepted."
        else -> "The address includes the credential, so keep it as secret as a password."
    }
}
