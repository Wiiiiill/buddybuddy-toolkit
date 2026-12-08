<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref } from 'vue';
import { useI18n } from 'vue-i18n';
import { EncodeFileToVideo, OpenPath, PickFile, PickSaveFile, SaveFileFromBase64 } from '../../wailsjs/go/main/App';
import { EventsOn } from '../../wailsjs/runtime';
import { decodeQRVideo } from '../lib/qrDecode';
import { showToast } from '../stores/toast';

const { t } = useI18n();

const tab = ref<'encode' | 'decode'>('encode');

// ---- 编码 ----
const inputPath = ref('');
const outputPath = ref('');
const chunkSize = ref(800);
const fps = ref(15);
const ecc = ref('M');
const scale = ref(6);
const compress = ref(true);
const encoding = ref(false);
const encodeDone = ref(0);
const encodeTotal = ref(0);
const encodeResult = ref<any>(null);

function suggestOutput(p: string) {
  return p.replace(/\.[^\\/]*$/, '') + '.qr.gif';
}

async function pickSource() {
  const p = await PickFile(t('fileVideo.chooseSourceTitle'), t('fileVideo.allFiles'), '*.*');
  if (p) {
    inputPath.value = p;
    if (!outputPath.value) outputPath.value = suggestOutput(p);
  }
}

async function pickOutput() {
  const p = await PickSaveFile(t('fileVideo.chooseOutputTitle'), 'transfer.qr.gif', 'GIF', '*.gif');
  if (p) outputPath.value = p;
}

async function startEncode() {
  if (!inputPath.value || !outputPath.value || encoding.value) return;
  encoding.value = true;
  encodeResult.value = null;
  encodeDone.value = 0;
  encodeTotal.value = 0;
  try {
    encodeResult.value = await EncodeFileToVideo(inputPath.value, outputPath.value, {
      chunkSize: chunkSize.value,
      fps: fps.value,
      scale: scale.value,
      margin: 4,
      ecc: ecc.value,
      compress: compress.value,
    });
    showToast(t('fileVideo.encodeDone'));
  } catch (err) {
    showToast(String(err), 'error');
  } finally {
    encoding.value = false;
  }
}

// ---- 解码 ----
const videoFile = ref<File | null>(null);
const decoding = ref(false);
const decodeFrame = ref(0);
const decodeFrameCount = ref(0);
const decodeReceived = ref(0);
const decodeTotal = ref(0);
const decoded = ref<{ name: string; data: Uint8Array } | null>(null);
const decodeError = ref('');

function onVideoChange(e: Event) {
  const files = (e.target as HTMLInputElement).files;
  videoFile.value = files && files.length ? files[0] : null;
  decoded.value = null;
  decodeError.value = '';
  decodeFrame.value = 0;
  decodeFrameCount.value = 0;
  decodeReceived.value = 0;
  decodeTotal.value = 0;
}

function mapError(msg: string) {
  if (msg.includes('UNSUPPORTED')) return t('fileVideo.errUnsupported');
  if (msg.includes('NO_META')) return t('fileVideo.errNoMeta');
  if (msg.includes('MISSING')) return t('fileVideo.errMissing');
  if (msg.includes('HASH_MISMATCH')) return t('fileVideo.errHash');
  if (msg.includes('EMPTY_VIDEO')) return t('fileVideo.errEmpty');
  if (msg.includes('NO_GZIP')) return t('fileVideo.errGzip');
  return msg;
}

async function startDecode() {
  if (!videoFile.value || decoding.value) return;
  decoding.value = true;
  decoded.value = null;
  decodeError.value = '';
  try {
    const res = await decodeQRVideo(videoFile.value, (p) => {
      decodeFrame.value = p.frame;
      decodeFrameCount.value = p.frameCount;
      decodeReceived.value = p.received;
      decodeTotal.value = p.total;
    });
    decoded.value = { name: res.name, data: res.data };
    showToast(t('fileVideo.decodeDone'));
  } catch (err) {
    decodeError.value = mapError(String(err));
  } finally {
    decoding.value = false;
  }
}

function bytesToBase64(bytes: Uint8Array): string {
  let bin = '';
  const step = 0x8000;
  for (let i = 0; i < bytes.length; i += step) {
    bin += String.fromCharCode.apply(null, Array.from(bytes.subarray(i, i + step)) as any);
  }
  return btoa(bin);
}

async function saveDecoded() {
  if (!decoded.value) return;
  const path = await PickSaveFile(t('fileVideo.saveFile'), decoded.value.name, t('fileVideo.allFiles'), '*.*');
  if (!path) return;
  try {
    await SaveFileFromBase64(path, bytesToBase64(decoded.value.data));
    showToast(t('fileVideo.saved'));
  } catch (err) {
    showToast(String(err), 'error');
  }
}

function formatBytes(n: number) {
  if (!n) return '0 B';
  if (n >= 1024 * 1024) return (n / 1024 / 1024).toFixed(2) + ' MB';
  if (n >= 1024) return (n / 1024).toFixed(1) + ' KB';
  return n + ' B';
}

async function openVideo() {
  if (encodeResult.value?.outputPath) {
    await OpenPath(encodeResult.value.outputPath);
  }
}

let offProgress: (() => void) | null = null;
onMounted(() => {
  offProgress = EventsOn('video:progress', (p: any) => {
    if (p?.phase !== 'encode') return;
    encodeDone.value = p.done;
    encodeTotal.value = p.total;
  });
});
onBeforeUnmount(() => offProgress?.());
</script>

<template>
  <div class="flex h-full flex-col overflow-y-auto">
    <div class="my-auto flex flex-col gap-3 p-5">
      <div role="tablist" class="tabs tabs-boxed w-fit">
        <button role="tab" :class="['tab', tab === 'encode' && 'tab-active']" @click="tab = 'encode'">
          {{ t('fileVideo.tabEncode') }}
        </button>
        <button role="tab" :class="['tab', tab === 'decode' && 'tab-active']" @click="tab = 'decode'">
          {{ t('fileVideo.tabDecode') }}
        </button>
      </div>

      <!-- 文件转视频 -->
      <template v-if="tab === 'encode'">
        <div class="alert alert-info py-2 text-xs">{{ t('fileVideo.chatTip') }}</div>
        <div class="rounded-box border border-base-content/20 p-4">
          <div class="mb-1 text-xs font-bold uppercase tracking-wide opacity-60">{{ t('fileVideo.sourceFile') }}</div>
          <div class="flex items-center gap-2">
            <input type="text" v-model="inputPath" :placeholder="t('fileVideo.sourceTip')" class="input input-bordered input-sm flex-1" />
            <button class="btn btn-sm" @click="pickSource">{{ t('fileVideo.chooseFile') }}</button>
          </div>
          <div class="mt-3 mb-1 text-xs font-bold uppercase tracking-wide opacity-60">{{ t('fileVideo.outputFile') }}</div>
          <div class="flex items-center gap-2">
            <input type="text" v-model="outputPath" :placeholder="t('fileVideo.outputTip')" class="input input-bordered input-sm flex-1" />
            <button class="btn btn-sm" @click="pickOutput">{{ t('fileVideo.chooseOutput') }}</button>
          </div>
        </div>

        <div class="rounded-box border border-base-content/20 p-4">
          <div class="grid grid-cols-2 gap-3">
            <label class="form-control">
              <span class="label-text mb-1 text-xs">{{ t('fileVideo.chunkSize') }}</span>
              <select v-model.number="chunkSize" class="select select-bordered select-sm">
                <option :value="512">{{ t('fileVideo.chunkSmall') }}</option>
                <option :value="800">{{ t('fileVideo.chunkMedium') }}</option>
                <option :value="1024">{{ t('fileVideo.chunkLarge') }}</option>
              </select>
            </label>
            <label class="form-control">
              <span class="label-text mb-1 text-xs">{{ t('fileVideo.fps') }}</span>
              <select v-model.number="fps" class="select select-bordered select-sm">
                <option :value="10">10</option>
                <option :value="15">15</option>
                <option :value="20">20</option>
              </select>
            </label>
            <label class="form-control">
              <span class="label-text mb-1 text-xs">{{ t('fileVideo.ecc') }}</span>
              <select v-model="ecc" class="select select-bordered select-sm">
                <option value="L">L</option>
                <option value="M">M</option>
                <option value="Q">Q</option>
                <option value="H">H</option>
              </select>
            </label>
            <label class="form-control">
              <span class="label-text mb-1 text-xs">{{ t('fileVideo.scale') }}</span>
              <select v-model.number="scale" class="select select-bordered select-sm">
                <option :value="4">4 px</option>
                <option :value="6">6 px</option>
                <option :value="8">8 px</option>
              </select>
            </label>
          </div>
          <label class="mt-3 flex items-center gap-2 text-sm">
            <input type="checkbox" v-model="compress" class="checkbox checkbox-sm" />
            {{ t('fileVideo.compress') }}
          </label>
        </div>

        <button class="btn btn-primary btn-sm w-fit" :disabled="encoding || !inputPath || !outputPath" @click="startEncode">
          {{ encoding ? t('fileVideo.encoding') : t('fileVideo.startEncode') }}
        </button>

        <div v-if="encoding || encodeTotal" class="flex items-center gap-3">
          <progress class="progress progress-primary h-1.5 flex-1" :value="encodeDone" :max="encodeTotal || 1"></progress>
          <span class="shrink-0 text-xs opacity-60">{{ encodeDone }}/{{ encodeTotal }}</span>
        </div>

        <div v-if="encodeResult" class="rounded-box border border-base-content/20 p-4 text-xs">
          <div class="mb-1 text-sm font-bold">{{ t('fileVideo.encodeResult') }}</div>
          <div class="grid grid-cols-2 gap-1 opacity-70">
            <span>{{ t('fileVideo.frames') }}: {{ encodeResult.frames }}</span>
            <span>{{ t('fileVideo.videoSize') }}: {{ formatBytes(encodeResult.videoBytes) }}</span>
            <span>{{ t('fileVideo.originalSize') }}: {{ formatBytes(encodeResult.originalBytes) }}</span>
            <span>{{ t('fileVideo.storedSize') }}: {{ formatBytes(encodeResult.storedBytes) }}</span>
          </div>
          <button class="btn btn-outline btn-xs mt-3" @click="openVideo">
            {{ t('fileVideo.openVideo') }}
          </button>
        </div>
      </template>

      <!-- 视频转文件 -->
      <template v-else>
        <div class="rounded-box border border-base-content/20 p-4">
          <div class="mb-2 text-xs font-bold uppercase tracking-wide opacity-60">{{ t('fileVideo.videoFile') }}</div>
          <input type="file" accept=".gif,image/gif" class="file-input file-input-bordered file-input-sm w-full" @change="onVideoChange" />
          <div class="mt-2 text-xs opacity-60">{{ t('fileVideo.decodeTip') }}</div>
          <div class="mt-1 text-xs opacity-60">{{ t('fileVideo.decodePickTip') }}</div>
        </div>

        <button class="btn btn-primary btn-sm w-fit" :disabled="decoding || !videoFile" @click="startDecode">
          {{ decoding ? t('fileVideo.decoding') : t('fileVideo.startDecode') }}
        </button>

        <div v-if="decoding || decodeFrameCount" class="flex items-center gap-3">
          <progress class="progress progress-primary h-1.5 flex-1" :value="decodeFrame" :max="decodeFrameCount || 1"></progress>
          <span class="shrink-0 text-xs opacity-60">{{ decodeFrame }}/{{ decodeFrameCount }}</span>
        </div>

        <div v-if="decodeError" class="alert alert-error py-2 text-xs">{{ decodeError }}</div>

        <div v-if="decoded" class="rounded-box border border-base-content/20 p-4 text-xs">
          <div class="mb-1 text-sm font-bold">{{ t('fileVideo.decodeDone') }}</div>
          <div class="opacity-70">{{ decoded.name }} · {{ formatBytes(decoded.data.length) }}</div>
          <button class="btn btn-primary btn-xs mt-3" @click="saveDecoded">{{ t('fileVideo.saveFile') }}</button>
        </div>
      </template>
    </div>
  </div>
</template>
