<script setup lang="ts">
// 两端共用同一组件和已确认的图稿，辅助说明由调用页面提供。
defineProps<{ caption: string }>()
const mark = new URL('../../../../packages/branding/assets/oryumo-mark.png', import.meta.url).href
const wordmark = new URL('../../../../packages/branding/assets/oryumo-wordmark.png', import.meta.url).href
</script>

<template>
  <!-- 整组标识只朗读一次；文字蒙版沿用原稿字形，并跟随系统主题切换前景色。 -->
  <div class="brand oryumo-brand" role="img" :aria-label="`Oryumo · ${caption}`">
    <img class="oryumo-brand__mark" :src="mark" alt="" width="512" height="512" aria-hidden="true" />
    <span class="oryumo-brand__type" aria-hidden="true">
      <span class="oryumo-brand__wordmark" :style="{ maskImage: `url(${wordmark})` }"></span>
      <small>{{ caption }}</small>
    </span>
  </div>
</template>

<style scoped>
/* 图文分别排版以适应窄侧栏，保留原稿比例，不压扁完整横版图片。 */
.oryumo-brand { display: flex; align-items: center; gap: 9px; min-width: 0; }
.oryumo-brand__mark { display: block; width: 36px; height: 36px; flex: 0 0 36px; }
.oryumo-brand__type { display: grid; gap: 1px; width: 108px; min-width: 0; }
.oryumo-brand__wordmark { display: block; width: 100%; aspect-ratio: 1415 / 365; background: var(--text); mask-repeat: no-repeat; mask-position: center; mask-size: contain; }
.oryumo-brand small { font-size: 11px; line-height: 1.2; color: var(--muted); letter-spacing: .2px; }
/* 深色背景只提高图形亮度，原有轮廓与透明通道保持一致。 */
@media (prefers-color-scheme: dark) { .oryumo-brand__mark { filter: brightness(1.5); } }
</style>
