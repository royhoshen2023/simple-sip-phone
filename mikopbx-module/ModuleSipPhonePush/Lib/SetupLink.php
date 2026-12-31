<?php

namespace Modules\ModuleSipPhonePush\Lib;

use MikoPBX\Common\Models\Extensions;
use MikoPBX\Common\Models\LanInterfaces;
use MikoPBX\Common\Models\PbxSettings;
use MikoPBX\Common\Models\Sip;

/**
 * Setup links for the Simple Sip Phone app: a link that opens the app with an extension's account
 * filled in, to send by Messages, WhatsApp or email, or to show as a QR code.
 *
 *     https://www.simplesipphone.app/setup/#v=1&s=<server>&u=<extension>&p=<SIP password>&t=udp|tcp&n=<name>
 *
 * Every value is percent-encoded (rawurlencode). The part after # is never sent to a web server: on an
 * iPhone with the app, iOS hands the whole link to the app (a universal link, see the website's
 * well-known/apple-app-site-association); without the app, the website's setup page shows the account
 * but not the password. The app reads it in SipPhone/SIP/SetupLink.swift.
 *
 * The link holds the SIP password, so anyone who has the message can register as that extension;
 * changing the extension's SIP password is what makes an old link stop working.
 */
class SetupLink
{
    public const BASE = 'https://www.simplesipphone.app/setup/';
    public const TRANSPORTS = ['udp', 'tcp'];

    /**
     * The link and the message to send for an extension.
     *
     * @return array{link: string, message: string, transport: string, note: string}
     * @throws \InvalidArgumentException with a message for the admin when something is wrong
     */
    public static function make(string $extension, string $server, string $transport): array
    {
        $extension = trim($extension);
        $server = self::normalizeServer($server);
        $transport = strtolower(trim($transport));
        if ($extension === '') {
            throw new \InvalidArgumentException('Choose an extension.');
        }
        if ($server === null) {
            throw new \InvalidArgumentException('Enter the address phones use for SIP: a host name or IPv4 address, with :port if it isn\'t 5060.');
        }
        if (!in_array($transport, self::TRANSPORTS, true)) {
            $transport = 'udp';
        }

        $peer = Sip::findFirst([
            'conditions' => "extension = :ext: AND type = 'peer'",
            'bind'       => ['ext' => $extension],
        ]);
        if ($peer === null) {
            throw new \InvalidArgumentException("Extension {$extension} isn't a SIP extension on this PBX.");
        }
        if ((string)$peer->disabled === '1') {
            throw new \InvalidArgumentException("Extension {$extension} is disabled.");
        }
        $password = (string)$peer->secret;
        if ($password === '') {
            throw new \InvalidArgumentException("Extension {$extension} has no SIP password.");
        }

        // An extension that MikoPBX limits to one transport can only be called over that one, so the
        // link uses it whatever was chosen. The app doesn't do TLS.
        $note = '';
        $allowed = strtolower(trim((string)$peer->transport));
        if ($allowed === Sip::TRANSPORT_TLS) {
            throw new \InvalidArgumentException("Extension {$extension} is set to TLS in MikoPBX, which the app doesn't support. Set its transport to UDP, TCP or automatic first.");
        }
        if (in_array($allowed, self::TRANSPORTS, true) && $allowed !== $transport) {
            $note = "Extension {$extension} accepts only " . strtoupper($allowed) . ' in MikoPBX, so the link uses ' . strtoupper($allowed) . '.';
            $transport = $allowed;
        }

        $name = self::name($extension);
        $fields = ['v' => '1', 's' => $server, 'u' => $extension, 'p' => $password, 't' => $transport];
        if ($name !== '') {
            $fields['n'] = $name;
        }
        $link = self::BASE . '#' . self::encode($fields);
        $message = "Tap to set up Simple Sip Phone for extension {$extension}:\n{$link}";
        return ['link' => $link, 'message' => $message, 'transport' => $transport, 'note' => $note];
    }

    /** "v=1&s=..." with every value percent-encoded, so &, #, + and spaces in a password survive. */
    public static function encode(array $fields): string
    {
        $parts = [];
        foreach ($fields as $key => $value) {
            $parts[] = $key . '=' . rawurlencode((string)$value);
        }
        return implode('&', $parts);
    }

    /**
     * host[:port] as the app accepts it (a host name or IPv4 address, port 1-65535; a port of 5060 is
     * dropped), or null.
     */
    public static function normalizeServer(string $server): ?string
    {
        $server = strtolower(trim($server));
        $server = preg_replace('~^sips?:~', '', $server);
        if (!preg_match('/^([a-z0-9](?:[a-z0-9.-]*[a-z0-9])?)(?::(\d{1,5}))?$/', $server, $m)) {
            return null;
        }
        $host = $m[1];
        $port = isset($m[2]) ? (int)$m[2] : 0;
        if (isset($m[2]) && ($port < 1 || $port > 65535)) {
            return null;
        }
        return ($port === 0 || $port === 5060) ? $host : "{$host}:{$port}";
    }

    /**
     * A first guess at the address phones use, from MikoPBX's network settings: the internet
     * interface's external host name or external IP (behind NAT) with the external SIP port, or else
     * its own IP with the SIP port. The admin can change it; the page remembers the last one used.
     */
    public static function suggestedServer(): string
    {
        try {
            $interface = LanInterfaces::findFirst("internet = '1'") ?: LanInterfaces::findFirst();
        } catch (\Throwable $e) {
            return '';
        }
        if (!$interface) {
            return '';
        }
        $sipPort = (int)PbxSettings::getValueByKey('SIPPort');
        $external = trim((string)$interface->exthostname) ?: trim((string)$interface->extipaddr);
        if ($external !== '') {
            $externalPort = (int)PbxSettings::getValueByKey('externalSIPPort');
            // extipaddr may already hold a port ("203.0.113.7:5062"); it is then the external SIP port.
            $address = str_contains($external, ':') ? $external : $external . ':' . ($externalPort ?: $sipPort ?: 5060);
        } else {
            $address = trim((string)$interface->ipaddr) . ':' . ($sipPort ?: 5060);
        }
        return self::normalizeServer($address) ?? '';
    }

    private static function name(string $extension): string
    {
        $record = Extensions::findFirst([
            'conditions' => 'number = :number: AND type = :type:',
            'bind'       => ['number' => $extension, 'type' => Extensions::TYPE_SIP],
        ]);
        return $record === null ? '' : trim((string)$record->callerid);
    }
}
