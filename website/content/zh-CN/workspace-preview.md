---
title: Botora 工作台预览
layout: false
search: false
head:
  - - meta
    - name: robots
      content: noindex
---

<script setup>
import { defineClientComponent } from 'vitepress'
const WorkspacePreview = defineClientComponent(() => import('../../.vitepress/theme/WorkspacePreview.vue'))
</script>

<WorkspacePreview />
