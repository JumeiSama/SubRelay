<template>
  <div class="flex flex-wrap items-center gap-3">
    <slot name="before"></slot>
    <button :aria-label="t('common.refresh')" @click="$emit('refresh')" :disabled="loading" class="btn btn-secondary">
      <Icon name="refresh" size="md" :class="[loading ? 'animate-spin' : '']" />
    </button>
    <slot name="after"></slot>
    <slot name="beforeCreate"></slot>
    <RelayControl v-if="isDesktop" kind="create" :label="t('admin.accounts.createAccount')" :press="() => { $emit('create') }" />
    <button v-else @click="$emit('create')" class="btn btn-primary">{{ t('admin.accounts.createAccount') }}</button>
    <slot name="afterCreate"></slot>
  </div>
</template>

<script setup lang="ts">
import RelayControl from '@/components/common/RelayControl.vue'
import { isDesktop } from '@/desktop'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'

defineProps(['loading'])
defineEmits(['refresh', 'create'])

const { t } = useI18n()
</script>
