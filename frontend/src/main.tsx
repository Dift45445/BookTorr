import React from 'react';
import {createRoot} from 'react-dom/client';
import {
  ThemeProvider,
  Toaster,
  ToasterComponent,
  ToasterProvider,
  configure,
} from '@gravity-ui/uikit';
import '@gravity-ui/uikit/styles/fonts.css';
import '@gravity-ui/uikit/styles/styles.css';
import './styles/theme.css';
import './styles/app.css';
import {AppProvider} from './app-context';
import {AudioPlayerProvider} from './audio/AudioPlayerContext';
import {App} from './App';

configure({lang: 'ru'});

const toaster = new Toaster();

const container = document.getElementById('root');
if (!container) throw new Error('Root container is missing');

createRoot(container).render(
  <ThemeProvider theme="light">
    <ToasterProvider toaster={toaster}>
      <AppProvider>
        <AudioPlayerProvider>
          <App />
        </AudioPlayerProvider>
      </AppProvider>
      <ToasterComponent />
    </ToasterProvider>
  </ThemeProvider>,
);
