---
title: Botora Workspace Preview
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
