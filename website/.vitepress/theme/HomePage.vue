<script setup lang="ts">
import { computed } from 'vue'
import { useData, withBase } from 'vitepress'
import { homeCopy } from './homeCopy'

const { lang } = useData()
const isChinese = computed(() => lang.value === 'zh-CN')
const isEnglish = computed(() => !isChinese.value)
const copy = computed(() => isChinese.value ? homeCopy.zh : homeCopy.en)
const prefix = computed(() => isChinese.value ? '/zh-CN' : '')
const guide = computed(() => withBase(prefix.value + '/guide/'))
const preview = computed(() => withBase(prefix.value + '/workspace-preview.html'))
const platforms = [
  { id: 'windows', name: 'Windows' },
  { id: 'macos', name: 'macOS' },
  { id: 'linux', name: 'Linux' }
] as const
</script>

<template>
  <main class="botora-home">
    <div class="home-container">
      <section class="hero" aria-labelledby="botora-home-title">
        <p class="hero-kicker">{{ copy.eyebrow }}</p>
        <h1 id="botora-home-title" :class="{ 'hero-title-en': isEnglish }">
          <span>{{ copy.title[0] }}</span> <span class="title-accent">{{ copy.title[1] }}</span>
        </h1>
        <p class="intro">{{ copy.intro }}</p>
        <div class="actions">
          <a class="action primary" :href="guide + 'getting-started.html'">{{ copy.start }}</a>
          <a class="action secondary" href="#workspace-preview">{{ copy.seeWorkspace }}</a>
        </div>
      </section>

      <figure class="product" aria-labelledby="workspace-preview">
        <figcaption class="product-caption">
          <div>
            <h2 id="workspace-preview">{{ copy.preview }}</h2>
            <p>{{ copy.previewCaption }}</p>
          </div>
          <a class="text-link" :href="preview" target="_blank" rel="noopener">{{ copy.openPreview }}</a>
        </figcaption>
        <iframe :src="preview" :title="copy.preview"></iframe>
      </figure>

      <section class="features" aria-labelledby="botora-features">
        <div class="section-heading">
          <h2 id="botora-features">{{ copy.featuresTitle }}</h2>
          <a class="text-link" :href="guide + 'features.html'">{{ copy.featuresLink }}</a>
        </div>
        <div class="feature-grid">
          <article v-for="feature in copy.features" :key="feature.title">
            <h3>{{ feature.title }}</h3>
            <p>{{ feature.detail }}</p>
          </article>
        </div>
      </section>

      <section class="install" aria-labelledby="botora-install">
        <div class="section-heading">
          <h2 id="botora-install">{{ copy.installTitle }}</h2>
          <a class="text-link" :href="guide + 'installation.html#source'">{{ copy.buildFromSource }}</a>
        </div>
        <p class="install-note">{{ copy.installNote }}</p>
        <ul class="platforms">
          <li v-for="platform in platforms" :key="platform.id">
            <a :href="guide + 'installation.html#' + platform.id">
              <strong>{{ platform.name }}</strong>
              <span>{{ copy.platforms[platform.id] }}</span>
            </a>
          </li>
        </ul>
        <div class="models">
          <p>{{ copy.models }}</p>
          <ul>
            <li v-for="item in copy.modelItems" :key="item">
              <a :href="guide + 'models.html'">{{ item }}</a>
            </li>
          </ul>
        </div>
      </section>

      <section class="docs-strip" aria-labelledby="botora-docs">
        <div class="section-heading">
          <h2 id="botora-docs">{{ copy.docsTitle }}</h2>
          <a class="text-link" :href="guide + 'faq.html'">FAQ</a>
        </div>
        <ul class="docs-grid">
          <li v-for="doc in copy.docsLinks" :key="doc.slug">
            <a :href="guide + doc.slug">
              <strong>{{ doc.title }}</strong>
              <span>{{ doc.detail }}</span>
            </a>
          </li>
        </ul>
      </section>
    </div>
  </main>
</template>

<style scoped>
.home-container {
  width: min(calc(100% - clamp(2rem, 8vw, 7rem)), 76rem);
  margin-inline: auto;
}

.hero {
  padding-block: clamp(3.5rem, 7vw, 6.25rem) clamp(2.7rem, 5.5vw, 4.9rem);
  text-align: center;
}

.hero-kicker {
  margin-bottom: 1.05rem;
  color: var(--accent);
  font-size: 0.82rem;
  font-weight: 650;
  letter-spacing: 0.08em;
  text-wrap: balance;
}

h1 {
  max-width: 66rem;
  margin-inline: auto;
  font-size: clamp(2.7rem, 6.1vw, 5.25rem);
  line-height: 1.1;
  font-weight: 700;
  letter-spacing: -0.032em;
  text-wrap: balance;
}

h1 span {
  display: inline-block;
}

.title-accent {
  color: var(--accent);
}

h1.hero-title-en {
  font-size: clamp(2.65rem, 5.5vw, 4.85rem);
}

.intro {
  max-width: 40rem;
  margin: 1.25rem auto 0;
  color: var(--muted);
  font-size: clamp(1rem, 1.3vw, 1.13rem);
  line-height: 1.72;
  text-wrap: pretty;
}

.actions {
  display: flex;
  flex-wrap: wrap;
  justify-content: center;
  gap: 0.7rem;
  margin-top: 1.6rem;
}

.action {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-height: 2.85rem;
  padding: 0.45rem 1.1rem;
  border: 1px solid transparent;
  border-radius: 0.55rem;
  font-size: 0.88rem;
  font-weight: 650;
}

.primary {
  color: var(--accent-ink);
  background: var(--accent);
}

.primary:hover {
  background: var(--accent-hover);
}

.secondary {
  border-color: var(--line-strong);
  background: var(--surface);
}

.secondary:hover {
  background: var(--tile);
}

.product {
  margin: 0;
}

.product-caption {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  justify-content: space-between;
  gap: 0.5rem 1rem;
  margin-bottom: 0.72rem;
}

.product-caption > div {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  gap: 0.15rem 0.65rem;
}

.product-caption h2 {
  font-size: 1.06rem;
  font-weight: 710;
  scroll-margin-top: calc(var(--vp-nav-height) + 1.15rem);
}

.product-caption p {
  color: var(--faint);
  font-size: 0.8rem;
}

.product iframe {
  display: block;
  width: 100%;
  height: clamp(27rem, 48vw, 38.75rem);
  border: 1px solid var(--line-strong);
  border-radius: 0.9rem;
  background: var(--main);
  box-shadow: var(--shadow-card);
}

.features {
  padding-block: clamp(3.5rem, 7vw, 5.25rem);
}

.section-heading {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 0.5rem 1rem;
  margin-bottom: 1.25rem;
}

.section-heading h2 {
  font-size: clamp(1.65rem, 3.1vw, 2.5rem);
  line-height: 1.17;
  font-weight: 730;
  letter-spacing: -0.04em;
}

.text-link {
  color: var(--accent);
  font-size: 0.84rem;
  font-weight: 640;
  text-underline-offset: 0.23em;
}

.text-link:hover {
  text-decoration: underline;
}

.feature-grid {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  border-top: 1px solid var(--line);
}

.feature-grid article {
  padding: 1.25rem clamp(1rem, 2.2vw, 1.75rem);
  border-bottom: 1px solid var(--line);
}

.feature-grid article:nth-child(3n + 1) {
  padding-inline-start: 0;
}

.feature-grid article:not(:nth-child(3n + 1)) {
  border-inline-start: 1px solid var(--line);
}

.feature-grid h3 {
  font-weight: 700;
}

.feature-grid p {
  margin-top: 0.45rem;
  color: var(--muted);
  line-height: 1.7;
}

.install {
  padding-block: clamp(2rem, 4.7vw, 3.5rem);
}

.install-note {
  margin-bottom: 1.1rem;
  color: var(--muted);
  font-size: 0.92rem;
  line-height: 1.65;
}

.platforms {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  border: 1px solid var(--line);
  border-radius: 0.65rem;
  background: var(--surface);
  overflow: hidden;
}

.platforms li + li {
  border-inline-start: 1px solid var(--line);
}

.platforms a {
  display: grid;
  align-content: center;
  gap: 0.2rem;
  height: 100%;
  min-height: 5.1rem;
  padding: 0.75rem 1.05rem;
}

.platforms a:hover {
  color: var(--accent);
  background: var(--tile);
}

.platforms span,
.models {
  color: var(--muted);
  font-size: 0.82rem;
}

.models,
.models ul {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  gap: 0.35rem 1.1rem;
}

.models {
  margin-top: 1.1rem;
}

.models ul {
  color: var(--text);
  font-weight: 600;
}

.models a:hover {
  color: var(--accent);
}

.docs-strip {
  padding-block: clamp(2rem, 4.7vw, 3.75rem);
  border-top: 1px solid var(--line);
}

.docs-grid {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 0.75rem;
}

.docs-grid a {
  display: grid;
  align-content: start;
  gap: 0.25rem;
  height: 100%;
  padding: 0.95rem 1rem;
  border: 1px solid var(--line);
  border-radius: 0.65rem;
  background: var(--surface);
}

.docs-grid a:hover {
  border-color: var(--line-strong);
  background: var(--tile);
}

.docs-grid strong {
  font-size: 0.94rem;
}

.docs-grid span {
  color: var(--muted);
  font-size: 0.8rem;
  line-height: 1.55;
}

@media (max-width: 58rem) {
  .docs-grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}

@media (max-width: 44rem) {
  .feature-grid {
    grid-template-columns: minmax(0, 1fr);
  }

  .feature-grid article {
    padding-inline: 0;
  }

  .feature-grid article:not(:nth-child(3n + 1)) {
    border-inline-start: 0;
  }

  .platforms {
    grid-template-columns: minmax(0, 1fr);
  }

  .platforms li + li {
    border-inline-start: 0;
    border-top: 1px solid var(--line);
  }

  .docs-grid {
    grid-template-columns: minmax(0, 1fr);
  }
}

@media (max-width: 28rem) {
  h1,
  h1.hero-title-en {
    font-size: 2.55rem;
  }

  .title-accent {
    display: block;
  }

  .section-heading {
    flex-wrap: wrap;
  }

  .platforms a {
    min-height: 4.4rem;
    padding-inline: 0.75rem;
  }
}
</style>
