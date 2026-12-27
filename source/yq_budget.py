"""Bundled yt-dlp progress hook. Only byte counts cross the local pipe."""
import os
import threading

from yt_dlp.postprocessor.common import PostProcessor


class YQBudgetPP(PostProcessor):
    def run(self, info):
        if not hasattr(self, '_pipe'):
            self._pipe = open(os.environ.pop('YQ_MEDIA_PIPE'), 'r+b', buffering=0)
            self._block = int(os.environ.pop('YQ_MEDIA_BLOCK'))
            self._lock = threading.Lock()
            self._previous = {}
            self._downloader.add_progress_hook(self._pace)
        return [], info

    def _pace(self, progress):
        key = progress.get('filename')
        with self._lock:
            if progress['status'] != 'downloading':
                self._previous.pop(key, None)
                return
            total = progress.get('downloaded_bytes') or 0
            previous = self._previous.get(key)
            # The first progress report includes an existing .part file.
            # A restarted request can also reset the byte counter.
            amount = min(total, self._block) if previous is None or total < previous else total - previous
            self._previous[key] = total
            if amount > 0:
                if self._pipe.write(amount.to_bytes(8, 'little')) != 8 or self._pipe.read(1) != b'+':
                    raise OSError('Media controller stopped')
