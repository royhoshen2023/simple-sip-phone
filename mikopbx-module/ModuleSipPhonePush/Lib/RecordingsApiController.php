<?php

namespace Modules\ModuleSipPhonePush\Lib;

use MikoPBX\Common\Models\CallDetailRecords;
use MikoPBX\Common\Models\Extensions;
use MikoPBX\Core\System\Storage\ConvertedRecordingCache;
use MikoPBX\Core\System\Storage\StorageAdapter;
use MikoPBX\Core\System\SystemMessages;
use Phalcon\Mvc\Controller;

/**
 * The SipPhone app's Recordings tab: recordings of the calls the signed-in extension made or answered.
 *
 * GET /pbxcore/api/sipphone/recordings?offset=0&limit=50   list, newest first
 * GET /pbxcore/api/sipphone/recordings/play?id=<cdr id>    the recording as MP3 (or WAV)
 *
 * Authenticated with the extension's own SIP credentials (see SipCredentials). Off until the admin
 * turns on "Let app users play recordings of their own calls" in the module's settings, for all
 * extensions or only some (see RecordingAccess). For an extension without access the list answers
 * enabled=false, with reason "off" (turned off) or "extension" (not for this extension), and
 * playback answers 403. An extension only gets calls where it is the
 * called party (dst_num) of the recorded leg, or the caller (src_num) from its own SIP channel, so
 * an outside caller showing the extension's number doesn't count. A call it didn't take part in
 * can't be listed or played, whatever id is asked for.
 */
class RecordingsApiController extends Controller
{
    use SipCredentials;

    private const PAGE_SIZE = 50;
    private const MAX_PAGE_SIZE = 100;
    private const MINE = '((src_num = :me: AND src_chan LIKE :chan:) OR dst_num = :me:)';
    private const RECORDED = "recordingfile IS NOT NULL AND recordingfile <> '' AND billsec > 0";

    public function listAction(): void
    {
        $me = $this->authenticatedExtension();
        if ($me === null) {
            $this->rejectLogin();
            return;
        }
        $access = RecordingAccess::state($me);
        if ($access !== RecordingAccess::ON) {
            $this->response->setPayloadSuccess([
                'result' => true, 'enabled' => false, 'reason' => $access, 'data' => [], 'hasMore' => false,
            ]);
            return;
        }

        $offset = max(0, (int)$this->request->getQuery('offset', 'int', 0));
        $limit = (int)$this->request->getQuery('limit', 'int', self::PAGE_SIZE);
        $limit = max(1, min(self::MAX_PAGE_SIZE, $limit));

        // One more than asked, to tell whether there is a next page.
        $rows = CallDetailRecords::find([
            'conditions' => self::MINE . ' AND ' . self::RECORDED,
            'bind'       => self::mine($me),
            'columns'    => 'id,start,src_chan,src_num,src_name,dst_num,dst_name,billsec',
            'order'      => 'start DESC, id DESC',
            'limit'      => $limit + 1,
            'offset'     => $offset,
        ])->toArray();
        $hasMore = count($rows) > $limit;
        $rows = array_slice($rows, 0, $limit);

        $names = self::extensionNames();
        $list = [];
        foreach ($rows as $row) {
            $outgoing = (string)$row['src_num'] === $me && str_starts_with((string)$row['src_chan'], "PJSIP/{$me}-");
            $number = (string)($outgoing ? $row['dst_num'] : $row['src_num']);
            $name = $names[$number] ?? trim((string)($outgoing ? $row['dst_name'] : $row['src_name']));
            $list[] = [
                'id'        => (int)$row['id'],
                'time'      => (int)strtotime((string)$row['start']),
                'direction' => $outgoing ? 'out' : 'in',
                'number'    => $number,
                'name'      => $name === $number ? '' : $name,
                'duration'  => (int)$row['billsec'],
            ];
        }

        $this->response->setPayloadSuccess([
            'result' => true, 'enabled' => true, 'data' => $list, 'hasMore' => $hasMore, 'you' => $me,
        ]);
    }

    public function playAction(): void
    {
        $me = $this->authenticatedExtension();
        if ($me === null) {
            $this->rejectLogin();
            return;
        }
        $access = RecordingAccess::state($me);
        if ($access !== RecordingAccess::ON) {
            $this->response->setPayloadError($access === RecordingAccess::OFF
                ? 'Recordings are turned off in the Simple Sip Phone module'
                : "Recordings are turned off for extension {$me} in the Simple Sip Phone module", 403);
            return;
        }

        $id = (int)$this->request->getQuery('id', 'int', 0);
        $record = $id <= 0 ? null : CallDetailRecords::findFirst([
            'conditions' => 'id = :id: AND ' . self::MINE . ' AND ' . self::RECORDED,
            'bind'       => ['id' => $id] + self::mine($me),
        ]);
        $file = $record === null ? null : self::playableFile((string)$record->recordingfile);
        if ($file === null) {
            $this->response->setPayloadError('Recording not found', 404);
            return;
        }

        $type = str_ends_with(strtolower($file), '.wav') ? 'audio/wav' : 'audio/mpeg';
        $this->response->setStatusCode(200);
        $this->response->setContentType($type);
        $this->response->setHeader('Content-Length', (string)filesize($file));
        $this->response->setHeader('Cache-Control', 'private, no-store');
        $this->response->setHeader('X-Accel-Buffering', 'no');
        if (method_exists($this->response, 'sendRaw')) {
            // MikoPBX's send() would wrap the body in JSON: send the file as it is.
            $this->response->setFileToSend($file, null, false);
            $this->response->sendRaw();
            return;
        }
        $this->response->sendHeaders();
        readfile($file);
        exit;
    }

    /** Bind values for MINE: the extension, and its own channels (PJSIP/201-0000002a). */
    private static function mine(string $me): array
    {
        return ['me' => $me, 'chan' => "PJSIP/{$me}-%"];
    }

    /** @return array<string, string> extension number => name */
    private static function extensionNames(): array
    {
        $names = [];
        foreach (Extensions::find(['columns' => 'number,callerid']) as $extension) {
            $name = trim((string)$extension->callerid);
            if ($name !== '') {
                $names[(string)$extension->number] = $name;
            }
        }
        return $names;
    }

    /**
     * The recording as a file the iPhone can play: MP3 as it is; WebM/Opus (MikoPBX 2025+) or WAV
     * converted to mono MP3 with MikoPBX's own cache; on versions without that cache, MP3 or WAV.
     */
    private static function playableFile(string $recordingfile): ?string
    {
        $file = null;
        try {
            if (class_exists(StorageAdapter::class)) {
                // Also finds recordings moved to S3 storage, and the file under another extension.
                $file = (new StorageAdapter())->getFileWithFallback($recordingfile);
            } else {
                $base = preg_replace('/\.(webm|mp3|wav)$/i', '', $recordingfile);
                foreach ([$recordingfile, "{$base}.mp3", "{$base}.wav"] as $candidate) {
                    if (is_file($candidate)) {
                        $file = $candidate;
                        break;
                    }
                }
            }
            if ($file === null || !is_readable($file)) {
                return null;
            }
            $extension = strtolower(pathinfo($file, PATHINFO_EXTENSION));
            if ($extension === 'mp3') {
                return $file;
            }
            if (class_exists(ConvertedRecordingCache::class)) {
                $converted = (new ConvertedRecordingCache())->get($file, 'mp3');
                if ($converted !== null) {
                    return $converted;
                }
            }
            return $extension === 'wav' ? $file : null;
        } catch (\Throwable $e) {
            SystemMessages::sysLogMsg(PushSender::LOG_TAG, "Recording {$recordingfile}: " . $e->getMessage(), LOG_WARNING);
            return null;
        }
    }
}
